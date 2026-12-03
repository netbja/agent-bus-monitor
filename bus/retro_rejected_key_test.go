package bus

import (
	"context"
	"strings"
	"testing"
)

// security on retro-yes-parser (report 1796252467475-0): the rejected list
// is master's alone at the broker. Its fields live in {p}:retros:rejected,
// a master-only kind: an agent user can read them (propose's repeat check)
// but never write or delete one; master's route and unreject can.
func TestRetroRejectedListIsMasters(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	open := func(role string) *Bus {
		x, err := Open(aclClientAs(t, b.r, role), p)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	agent, master := open(ACLAgent), open(ACLMaster)
	// an agent files a retro; the person says no; master routes it
	r, err := agent.RetroPropose(ctx, retroRec("ra", "never again"), 0, 0)
	if err != nil {
		t.Fatalf("agent's propose: %v", err)
	}
	answer(t, b, ctx, r.AskID, 1, "no")
	if _, err := master.RetroRoute(ctx, "ra"); err != nil {
		t.Fatalf("master's route: %v", err)
	}
	f := rejectedHashField(r.Rows[0].File, r.Rows[0].Lesson)
	if v, _ := b.r.HGet(ctx, RetroRejectedKey(p), f).Result(); v != "ra#1" {
		t.Fatalf("rejected list %q", v)
	}
	if n, _ := b.r.HLen(ctx, RetrosKey(p)).Result(); n != 1 {
		t.Fatalf("{p}:retros holds a rejected field: %d fields", n)
	}
	// the agent reads it (its repeat check) and writes none of it
	if _, err := agent.RetroPropose(ctx, retroRec("rb", "Never  again"), 0, 0); err == nil || !strings.Contains(err.Error(), "repeats a rejected proposal") {
		t.Fatalf("an agent's repeat: %v", err)
	}
	for name, write := range map[string]func() error{
		"HDEL": func() error { return agent.r.HDel(ctx, RetroRejectedKey(p), f).Err() },
		"HSET": func() error { return agent.r.HSet(ctx, RetroRejectedKey(p), "x|y", "z#1").Err() },
		"DEL":  func() error { return agent.r.Del(ctx, RetroRejectedKey(p)).Err() },
	} {
		if err := write(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
			t.Errorf("agent %s: %v", name, err)
		}
	}
	if v, _ := b.r.HGet(ctx, RetroRejectedKey(p), f).Result(); v != "ra#1" {
		t.Fatalf("after the agent's tries %q", v)
	}
	if rej, err := agent.RetroRejected(ctx, ""); err != nil || len(rej) != 1 || rej[0].From != "ra#1" {
		t.Fatalf("agent reads the list: %+v %v", rej, err)
	}
}

// Unreject, master's: the agent user is refused at the broker; master's
// clears the field from the master-only key.
func TestRetroUnrejectIsMastersAtTheBroker(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	rec := routedBefore(t, b, ctx, "uk", "1 — yes, apply it")
	agent, err := Open(aclClientAs(t, b.r, ACLAgent), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.RetroUnreject(ctx, "uk", 1); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Fatalf("agent's unreject: %v", err)
	}
	f := rejectedHashField(rec.Rows[0].File, rec.Rows[0].Lesson)
	if v, _ := b.r.HGet(ctx, RetroRejectedKey(p), f).Result(); v != "uk#1" {
		t.Fatalf("after the agent's unreject %q", v)
	}
	master, err := Open(aclClientAs(t, b.r, ACLMaster), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := master.RetroUnreject(ctx, "uk", 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.HExists(ctx, RetroRejectedKey(p), f).Result(); n {
		t.Fatal("still rejected")
	}
}

// The rejected fields an earlier release wrote into {p}:retros (rej|<file>|
// <lesson>) still refuse a repeat and list, and master's first route or
// unreject moves them all to the master-only key, in one script, keeping a
// value the new key already holds.
func TestRetroRejectedLegacyFieldsMigrate(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	legacy := func(file, lesson, from string) {
		if err := b.r.HSet(ctx, RetrosKey(p), "rej|"+file+"|"+NormLesson(lesson), from).Err(); err != nil {
			t.Fatal(err)
		}
	}
	legacy("skills/agent-bus/SKILL.md", "old no", "old#1")
	legacy("AGENTS.md", "both", "old#2")
	if err := b.r.HSet(ctx, RetroRejectedKey(p), rejectedHashField("AGENTS.md", "both"), "new#1").Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RetroPropose(ctx, retroRec("rl", "Old  no"), 0, 0); err == nil || !strings.Contains(err.Error(), "repeats a rejected proposal") {
		t.Fatalf("a legacy rejection: %v", err)
	}
	if rej, _ := b.RetroRejected(ctx, ""); len(rej) != 2 {
		t.Fatalf("listed before the move: %+v", rej)
	}
	r := propose(t, b, ctx, retroRec("rm", "something new"))
	answer(t, b, ctx, r.AskID, 1, "later")
	if _, err := b.RetroRoute(ctx, "rm"); err != nil {
		t.Fatal(err)
	}
	all, _ := b.r.HGetAll(ctx, RetrosKey(p)).Result()
	for f := range all {
		if strings.HasPrefix(f, "rej|") {
			t.Fatalf("a legacy field left: %q", f)
		}
	}
	moved, _ := b.r.HGetAll(ctx, RetroRejectedKey(p)).Result()
	if moved[rejectedHashField("skills/agent-bus/SKILL.md", "old no")] != "old#1" || moved[rejectedHashField("AGENTS.md", "both")] != "new#1" || len(moved) != 2 {
		t.Fatalf("moved %v", moved)
	}
	if _, err := b.RetroPropose(ctx, retroRec("rn", "old no"), 0, 0); err == nil {
		t.Fatal("a moved rejection no longer refuses")
	}
}

// foureyes' follow-up (reported with retro-yes-parser): Redis returns a
// one-word error_reply as "ERR RETRO_CHANGED", so retroUpdate's retry never
// matched; a record changed between read and write now retries.
func TestRetroUpdateRetriesAChangedRecord(t *testing.T) {
	b, ctx := retroWorld(t)
	propose(t, b, ctx, retroRec("rc", "a lesson"))
	calls := 0
	rec, err := b.retroUpdate(ctx, "rc", func(r *RetroRecord) error {
		calls++
		if calls == 1 { // another writer, between this read and its write
			other := *r
			other.Notes = append(other.Notes, "by another")
			if err := b.r.HSet(ctx, RetrosKey(b.project), "rc", mustJSON(t, other)).Err(); err != nil {
				return err
			}
		}
		r.PR = 7
		return nil
	})
	if err != nil || calls != 2 || rec.PR != 7 {
		t.Fatalf("calls %d, %+v, %v", calls, rec, err)
	}
	got, _ := b.Retro(ctx, "rc")
	if got.PR != 7 || len(got.Notes) != 1 {
		t.Fatalf("stored %+v", got)
	}
}

var _ = context.Background

// An install whose users.acl predates the master-only kind (broker.acl on,
// not remade with acl off then on): master's route still records the
// rejection, in the legacy field, and the list still refuses the repeat;
// unreject is refused, naming the remedy.
func TestRetroRejectedOnAnOlderACL(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	name := "acltest-oldmaster-" + strings.ToLower(t.Name())
	args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
	for _, r := range ACLRules(ACLMaster) {
		if r != "~*:retros:rejected" {
			args = append(args, r)
		}
	}
	if err := b.r.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
	master, err := Open(aclClientAsUser(t, name), p)
	if err != nil {
		t.Fatal(err)
	}
	r := propose(t, b, ctx, retroRec("ro", "old acl no"))
	answer(t, b, ctx, r.AskID, 1, "no")
	if _, err := master.RetroRoute(ctx, "ro"); err != nil {
		t.Fatalf("route on an older ACL: %v", err)
	}
	if v, _ := b.r.HGet(ctx, RetrosKey(p), rejectedField(r.Rows[0].File, r.Rows[0].Lesson)).Result(); v != "ro#1" {
		t.Fatalf("legacy field %q", v)
	}
	if _, err := b.RetroPropose(ctx, retroRec("rp", "old acl no"), 0, 0); err == nil {
		t.Fatal("a repeat passed")
	}
	// a yes with words the old parser rejected, its field left in {p}:retros
	q := routedBefore(t, b, ctx, "rq", "yes, apply it")
	f := rejectedHashField(q.Rows[0].File, q.Rows[0].Lesson)
	b.r.HDel(ctx, RetroRejectedKey(p), f)
	b.r.HSet(ctx, RetrosKey(p), "rej|"+f, "rq#1")
	if err := master.RetroUnreject(ctx, "rq", 1); err == nil || !strings.Contains(err.Error(), "acl off") {
		t.Fatalf("unreject on an older ACL: %v", err)
	}
	if v, _ := b.r.HGet(ctx, RetrosKey(p), "rej|"+f).Result(); v != "rq#1" {
		t.Fatalf("the legacy field after a refused unreject: %q", v)
	}
}

// Unreject on a rejection an earlier release left in {p}:retros: master's
// unreject moves it first, then clears it.
func TestRetroUnrejectALegacyField(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	q := routedBefore(t, b, ctx, "ul", "yes, apply it")
	f := rejectedHashField(q.Rows[0].File, q.Rows[0].Lesson)
	b.r.HDel(ctx, RetroRejectedKey(p), f)
	b.r.HSet(ctx, RetrosKey(p), "rej|"+f, "ul#1")
	if err := b.RetroUnreject(ctx, "ul", 1); err != nil {
		t.Fatal(err)
	}
	if ok, _ := b.r.HExists(ctx, RetrosKey(p), "rej|"+f).Result(); ok {
		t.Fatal("the legacy field stayed")
	}
	if ok, _ := b.r.HExists(ctx, RetroRejectedKey(p), f).Result(); ok {
		t.Fatal("still rejected")
	}
}

// reviewer-codex on c32cc6d6: the repeat check holds through the store. A
// rejection master routes between propose's read of the list and its store
// makes the store fail (WATCH), and the retry refuses the repeat; nothing is
// filed. Under the agent user, as propose runs.
func TestRetroProposeRepeatCheckIsAtomic(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	agent, err := Open(aclClientAs(t, b.r, ACLAgent), p)
	if err != nil {
		t.Fatal(err)
	}
	r := retroRec("ra", "raced lesson")
	f := rejectedHashField(r.Rows[0].File, r.Rows[0].Lesson)
	calls := 0
	retroProposeHook = func() {
		calls++
		if calls == 1 { // master routes the rejection now
			if err := b.r.HSet(ctx, RetroRejectedKey(p), f, "other#1").Err(); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { retroProposeHook = nil })
	if _, err := agent.RetroPropose(ctx, r, 0, 0); err == nil || !strings.Contains(err.Error(), "repeats a rejected proposal") {
		t.Fatalf("a rejection routed during propose: %v (hook %d)", err, calls)
	}
	if _, err := b.Retro(ctx, "ra"); err == nil {
		t.Fatal("the repeat was filed")
	}
	if calls != 1 {
		t.Fatalf("the store ran %d times past the read: the race was not caught by the read again", calls)
	}
}
