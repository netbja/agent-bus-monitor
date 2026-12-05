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

// toLegacy puts a rejection back as an earlier release left it: the rej|
// field in {p}:retros, not in the list, the move not done yet.
func toLegacy(t *testing.T, b *Bus, field, from string) {
	t.Helper()
	ctx := context.Background()
	p := b.Project()
	if err := b.r.HDel(ctx, RetroRejectedKey(p), field, retroRejectedMoved).Err(); err != nil {
		t.Fatal(err)
	}
	if err := b.r.HSet(ctx, RetrosKey(p), "rej|"+field, from).Err(); err != nil {
		t.Fatal(err)
	}
}

// The rejected fields an earlier release wrote into {p}:retros still refuse
// a repeat and list until master's first route or unreject moves them, once:
// only a field whose <task>#<n> names a routed retro's row recorded rejected,
// with that row's file and lesson, is moved (keeping a value the list already
// holds); any other is dropped (security F1 on c32cc6d6: an agent-written
// field never becomes a master-only rejection); then the move is marked done
// and the old fields are read no more.
func TestRetroRejectedLegacyFieldsMigrate(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	// a real rejection, routed by an earlier release
	r := propose(t, b, ctx, retroRec("lg", "old no", "both"))
	answer(t, b, ctx, r.AskID, 1, "no")
	answer(t, b, ctx, r.AskID, 2, "no")
	if _, err := b.RetroRoute(ctx, "lg"); err != nil {
		t.Fatal(err)
	}
	m := propose(t, b, ctx, retroRec("mm", "something new"))
	answer(t, b, ctx, m.AskID, 1, "later")
	if _, err := b.RetroRoute(ctx, "mm"); err != nil { // routed, its row not rejected
		t.Fatal(err)
	}
	oldNo := rejectedHashField(r.Rows[0].File, "old no")
	both := rejectedHashField(r.Rows[1].File, "both")
	toLegacy(t, b, oldNo, "lg#1")
	toLegacy(t, b, both, "lg#2")
	if err := b.r.HSet(ctx, RetroRejectedKey(p), both, "new#1").Err(); err != nil {
		t.Fatal(err)
	}
	// an agent's own fields: one naming no retro, one naming a routed row not
	// rejected (its file and lesson right), one naming a rejected row with
	// another lesson
	forged := map[string]string{
		rejectedHashField("AGENTS.md", "junk"):             "x#1",
		rejectedHashField(m.Rows[0].File, "something new"): "mm#1",
		rejectedHashField(r.Rows[0].File, "another"):       "lg#1",
	}
	for f, v := range forged {
		b.r.HSet(ctx, RetrosKey(p), "rej|"+f, v)
	}
	if _, err := b.RetroPropose(ctx, retroRec("rl", "Old  no"), 0, 0); err == nil || !strings.Contains(err.Error(), "repeats a rejected proposal") {
		t.Fatalf("a legacy rejection: %v", err)
	}
	if rej, _ := b.RetroRejected(ctx, ""); len(rej) != 5 {
		t.Fatalf("listed before the move: %+v", rej)
	}
	z := propose(t, b, ctx, retroRec("zz", "the next one"))
	answer(t, b, ctx, z.AskID, 1, "later")
	if _, err := b.RetroRoute(ctx, "zz"); err != nil { // master's next act: the move
		t.Fatal(err)
	}
	all, _ := b.r.HGetAll(ctx, RetrosKey(p)).Result()
	for f := range all {
		if strings.HasPrefix(f, "rej|") {
			t.Fatalf("a legacy field left: %q", f)
		}
	}
	moved, _ := b.r.HGetAll(ctx, RetroRejectedKey(p)).Result()
	if moved[oldNo] != "lg#1" || moved[both] != "new#1" || moved[retroRejectedMoved] == "" || len(moved) != 3 {
		t.Fatalf("moved %v", moved)
	}
	if rej, _ := b.RetroRejected(ctx, ""); len(rej) != 2 {
		t.Fatalf("listed after the move: %+v", rej)
	}
	if _, err := b.RetroPropose(ctx, retroRec("rn", "old no"), 0, 0); err == nil {
		t.Fatal("a moved rejection no longer refuses")
	}
	// after the move, an old field an agent writes again is read no more,
	// refuses nothing, and a later move moves nothing (security F1)
	agent, err := Open(aclClientAs(t, b.r, ACLAgent), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.r.HSet(ctx, RetrosKey(p), "rej|"+rejectedHashField("AGENTS.md", "late"), "lg#1").Err(); err != nil {
		t.Fatalf("the agent writes {p}:retros: %v", err)
	}
	if err := b.moveRejected(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := b.r.HExists(ctx, RetroRejectedKey(p), rejectedHashField("AGENTS.md", "late")).Result(); ok {
		t.Fatal("an agent's field moved after the move")
	}
	if _, err := b.RetroPropose(ctx, retroRecFile("rj", "AGENTS.md", "junk"), 0, 0); err != nil {
		t.Fatalf("a forged rejection still refuses: %v", err)
	}
	if _, err := b.RetroPropose(ctx, retroRecFile("rk", "AGENTS.md", "late"), 0, 0); err != nil {
		t.Fatalf("an old field written after the move refuses: %v", err)
	}
	if rej, _ := b.RetroRejected(ctx, ""); len(rej) != 2 {
		t.Fatalf("an old field read after the move: %+v", rej)
	}
}

// retroRecFile is retroRec with one row on file.
func retroRecFile(task, file, lesson string) RetroRecord {
	r := retroRec(task, lesson)
	r.Rows[0].File = file
	if !RetroDestinationFile(r.Rows[0].Destination, file) {
		r.Rows[0].Destination = "context"
	}
	withPatch(&r.Rows[0])
	return r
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
	toLegacy(t, b, f, "rq#1")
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
	toLegacy(t, b, f, "ul#1")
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

// The script itself stops once the move is marked done: a later call moves
// nothing and drops nothing, whatever it is handed.
func TestRetroMoveRejectedScriptRunsOnce(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	keys := []string{RetrosKey(p), RetroRejectedKey(p)}
	b.r.HSet(ctx, RetroRejectedKey(p), retroRejectedMoved, "1")
	b.r.HSet(ctx, RetrosKey(p), "rej|AGENTS.md|x", "t#1")
	n, err := retroMoveRejected.Run(ctx, b.r, keys, "rej|AGENTS.md|x", "t#1").Int()
	if err != nil || n != 0 {
		t.Fatalf("after the move: %d %v", n, err)
	}
	if v, _ := b.r.HGet(ctx, RetrosKey(p), "rej|AGENTS.md|x").Result(); v != "t#1" {
		t.Fatal("a field dropped after the move")
	}
	if ok, _ := b.r.HExists(ctx, RetroRejectedKey(p), "AGENTS.md|x").Result(); ok {
		t.Fatal("a field moved after the move")
	}
}

// security F1 on the WATCH propose: the move's marker is read in the same
// transaction. A move master runs between propose's read and its store (an
// agent's forged rej| field dropped, the marker set) fails the store; the
// retry reads the marker, checks no legacy field, and files the proposal.
func TestRetroProposeSeesAMoveInBetween(t *testing.T) {
	b, ctx := retroWorld(t)
	p := b.Project()
	agent, err := Open(aclClientAs(t, b.r, ACLAgent), p)
	if err != nil {
		t.Fatal(err)
	}
	r := retroRec("mv", "a forged lesson")
	if err := agent.r.HSet(ctx, RetrosKey(p), rejectedField(r.Rows[0].File, r.Rows[0].Lesson), "nobody#1").Err(); err != nil {
		t.Fatal(err)
	}
	calls := 0
	retroProposeHook = func() {
		calls++
		if calls == 1 { // master's next act moves the legacy fields now
			if err := b.moveRejected(ctx); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { retroProposeHook = nil })
	if _, err := agent.RetroPropose(ctx, r, 0, 0); err != nil {
		t.Fatalf("a forged field dropped by a move in between still refuses: %v (hook %d)", err, calls)
	}
	if calls != 2 {
		t.Fatalf("the store ran %d times past the read: the move was not seen in between", calls)
	}
}
