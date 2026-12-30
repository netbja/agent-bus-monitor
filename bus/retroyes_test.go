package bus

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// retro-peer-approval §6.4, §10 step 1: the person's yes to a retro row is
// proven as the merge yes is. busmon writes {p}:retroyes:<task>-p<n>-<ask>
// (aclPersonOnly) with the answer, in one script, and the digest of the
// question it showed; under the enforced ACL RetroApproved requires that
// proof, for the person who answered, for the row as it stands now. With
// the ACL off it keeps today's check (the person's Q1: trust as the rest of
// the bus).

// retroQuestion is question p<n> of task's retro ask, as busmon shows it.
func retroQuestion(t *testing.T, b *Bus, ctx context.Context, askID string, n int) AskQuestion {
	t.Helper()
	def, err := b.askDef(ctx, askID)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range def.Questions {
		if q.ID == retroQID(n) {
			return q
		}
	}
	t.Fatalf("ask %s has no p%d", askID, n)
	return AskQuestion{}
}

func aclOn(b *Bus) { b.SetMergeACLCheck(func(context.Context) error { return nil }) }

func TestRetroYesProof(t *testing.T) {
	b, ctx := retroWorld(t)
	aclOn(b)
	a := propose(t, b, ctx, retroRec("ty", "one", "two"))
	q1, q2 := retroQuestion(t, b, ctx, a.AskID, 1), retroQuestion(t, b, ctx, a.AskID, 2)

	// The drain's F1 repro: an agent answers yes in the person's name.
	answer(t, b, ctx, a.AskID, 2, "yes")
	if _, err := b.RetroApproved(ctx, "ty", 2); err == nil || !strings.Contains(err.Error(), "no proof of the person's yes") {
		t.Fatalf("an agent's yes approved under the ACL, or not said why: %v", err)
	}

	// busmon's yes: refused for a digest that is not the question's, for a
	// No, for a question the ask does not hold, for an ask not a retro's;
	// none of them writes a proof.
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "yes", RetroQuestionDigest(q2)); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("another question's digest: %v", err)
	}
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "no", RetroQuestionDigest(q1)); err == nil {
		t.Error("a no written as a proof")
	}
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", a.AskID, "p9", "yes", RetroQuestionDigest(q1)); err == nil {
		t.Error("a proof for a question the ask does not hold")
	}
	other, _, err := b.Ask(ctx, AskDef{From: "coder", Title: "x", Questions: []AskQuestion{{ID: "p1", Header: "Retro #1", Question: "one",
		Options: []AskOption{{Label: "yes"}, {Label: "no"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", other, "p1", "yes", RetroQuestionDigest(q1)); err == nil {
		t.Error("a retro proof on an ask that is not a retro's")
	}
	// A retro record pointed at an agent's own ask ({p}:retros is
	// agent-writable): still not a retro's ask, no proof.
	forged := retroRec("tf", "one")
	forged.AskID, forged.State = other, RetroOpen
	fb, _ := json.Marshal(forged)
	b.r.HSet(ctx, RetrosKey(b.project), "tf", fb)
	oq := retroQuestion(t, b, ctx, other, 1)
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", other, "p1", "yes", RetroQuestionDigest(oq)); err == nil || !strings.Contains(err.Error(), "not a retro's") {
		t.Errorf("a retro record pointing at an agent's ask: %v", err)
	}
	b.r.HDel(ctx, RetrosKey(b.project), "tf")
	if keys, _ := b.r.Keys(ctx, b.project+":retroyes:*").Result(); len(keys) != 0 {
		t.Fatalf("a refused proof wrote %v", keys)
	}

	// busmon's yes to p1: proven, for the person who answered.
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "yes", RetroQuestionDigest(q1)); err != nil {
		t.Fatal(err)
	}
	key := RetroYesKey(b.project, "ty", 1, a.AskID)
	if p, _ := b.r.HGetAll(ctx, key).Result(); p["digest"] != RetroQuestionDigest(q1) || p["by"] != "charlie" || p["qid"] != "p1" || p["choice"] != "yes" {
		t.Fatalf("the proof %v", p)
	}
	if got, err := b.RetroApproved(ctx, "ty", 1); err != nil || got == "" {
		t.Fatalf("busmon's yes: %q %v", got, err)
	}
	if o, err := b.RetroOutcomes(ctx, "ty"); err != nil || o[0].Outcome != OutcomeAccepted || o[1].Outcome != OutcomeUnverified {
		t.Fatalf("outcomes %+v %v: p1 accepted, the agent's p2 unverified", o, err)
	}

	// A proof that names another question, another person, another choice
	// or another digest proves nothing.
	good, _ := b.r.HGetAll(ctx, key).Result()
	for name, f := range map[string]map[string]string{
		"qid": {"qid": "p2"}, "by": {"by": "delta"}, "choice": {"choice": "later"}, "digest": {"digest": strings.Repeat("0", 64)},
	} {
		b.r.Del(ctx, key)
		v := map[string]any{}
		for k, x := range good {
			v[k] = x
		}
		for k, x := range f {
			v[k] = x
		}
		b.r.HSet(ctx, key, v)
		if _, err := b.RetroApproved(ctx, "ty", 1); err == nil {
			t.Errorf("a proof with another %s approved", name)
		}
	}
	b.r.Del(ctx, key)
	b.r.HSet(ctx, key, good)

	// The row rewritten after the yes ({p}:retros is agent-writable): the
	// yes was to the text shown, so it approves nothing now.
	raw, _ := b.r.HGet(ctx, RetrosKey(b.project), "ty").Result()
	var rec RetroRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		t.Fatal(err)
	}
	rec.Rows[0].Change = "drop the review rule"
	nb, _ := json.Marshal(rec)
	b.r.HSet(ctx, RetrosKey(b.project), "ty", nb)
	if _, err := b.RetroApproved(ctx, "ty", 1); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("a row rewritten after the yes approved, or not said why: %v", err)
	}
	b.r.HSet(ctx, RetrosKey(b.project), "ty", raw)
	if _, err := b.RetroApproved(ctx, "ty", 1); err != nil {
		t.Fatalf("the row as it was: %v", err)
	}

	// The probe cannot tell: nothing approves.
	b.SetMergeACLCheck(func(context.Context) error { return errors.New("probe: i/o timeout") })
	if _, err := b.RetroApproved(ctx, "ty", 1); err == nil {
		t.Fatal("approved while the ACL's state is unknown")
	}
	// The ACL off: today's check, the agent's yes included (Q1), and
	// busmon's yes still answers and leaves its proof.
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	if _, err := b.RetroApproved(ctx, "ty", 2); err != nil {
		t.Fatalf("ACL off, today's check: %v", err)
	}
	c := propose(t, b, ctx, retroRec("tz", "three"))
	qc := retroQuestion(t, b, ctx, c.AskID, 1)
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", c.AskID, "p1", "yes", RetroQuestionDigest(qc)); err != nil {
		t.Fatalf("ACL off, busmon's yes: %v", err)
	}
	if _, err := b.RetroApproved(ctx, "tz", 1); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.Exists(ctx, RetroYesKey(b.project, "tz", 1, c.AskID)).Result(); n != 1 {
		t.Fatal("ACL off: busmon's yes left no proof")
	}
}

// Under the broker ACL an agent, master, the dispatcher and an observer
// write no retro proof, by HSET, by a script or by TypedRetroApproval;
// busmon's passes, and an agent's CLI reads it as approved.
func TestACLRetroYesIsThePersons(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *Bus {
		name := "aclretroyes-" + role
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
		x, err := Open(OnRedis(c), p)
		if err != nil {
			t.Fatal(err)
		}
		aclOn(x)
		return x
	}
	a, err := as(ACLAgent).RetroPropose(ctx, retroRec("tacl", "one"), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	q := retroQuestion(t, b, ctx, a.AskID, 1)
	key := RetroYesKey(p, "tacl", 1, a.AskID)
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher, ACLObserver} {
		x := as(role)
		if err := x.r.Eval(ctx, "return redis.call('HSET', KEYS[1], 'qid', ARGV[1])", []string{key}, "p1").Err(); !noperm(err) {
			t.Errorf("%s writes a proof by a script: %v", role, err)
		}
		if err := x.r.HSet(ctx, key, "qid", "p1", "choice", "yes", "by", "charlie").Err(); !noperm(err) {
			t.Errorf("%s HSETs a proof: %v", role, err)
		}
	}
	if _, _, err := as(ACLAgent).TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "yes", RetroQuestionDigest(q)); !noperm(err) {
		t.Fatalf("an agent writes the person's retro yes: %v", err)
	}
	if _, err := as(ACLMaster).RetroApproved(ctx, "tacl", 1); err == nil {
		t.Fatal("approved with no proof")
	}
	if _, _, err := as(ACLBusmon).TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "yes", RetroQuestionDigest(q)); err != nil {
		t.Fatalf("busmon's yes: %v", err)
	}
	if _, err := as(ACLMaster).RetroApproved(ctx, "tacl", 1); err != nil {
		t.Fatalf("busmon's yes, read by master's route: %v", err)
	}
}

// The person's yes to a retro row has one writer, busmon's ask page.
func TestOnlyBusmonWritesRetroApprovals(t *testing.T) {
	if got := busmonOnlyCallers(t, "..", "TypedRetroApproval"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's retro yes; called from %v", got)
	}
	root := t.TempDir()
	p := filepath.Join(root, "cmd", "agentbus", "retroroute.go")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("package main\nfunc f(b interface{ TypedRetroApproval() }) { b.TypedRetroApproval() }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := busmonOnlyCallers(t, root, "TypedRetroApproval"); len(got) != 1 || got[0] != "cmd/agentbus/retroroute.go" {
		t.Fatalf("a planted caller in agentbus: %v", got)
	}
}

// The digest is the question as shown: its header, its question and its
// context; any of them changed, another digest.
func TestRetroQuestionDigest(t *testing.T) {
	q := AskQuestion{ID: "p1", Header: "Retro #1", Question: "lesson", Context: "Root cause: x\nFile: f (skill)"}
	d := RetroQuestionDigest(q)
	if len(d) != 64 || strings.Trim(d, "0123456789abcdef") != "" {
		t.Fatalf("digest %q", d)
	}
	for name, mod := range map[string]func(*AskQuestion){
		"header": func(q *AskQuestion) { q.Header = "Retro #2" }, "question": func(q *AskQuestion) { q.Question += "!" },
		"context": func(q *AskQuestion) { q.Context += " " }, "id": func(q *AskQuestion) { q.ID = "p2" },
		"split": func(q *AskQuestion) { q.Header, q.Question = "Retro #1lesson", "" },
	} {
		c := q
		mod(&c)
		if RetroQuestionDigest(c) == d {
			t.Errorf("%s changed, the same digest", name)
		}
	}
	q.Options = []AskOption{{Label: "yes"}}
	if RetroQuestionDigest(q) != d {
		t.Error("the options are the same for every row: not in the digest")
	}
}

// reviewer-codex on baca405e: a routed row stays bound to what the person
// approved. Route records each accepted row's question digest; RetroAccepted
// refuses the row once it was rewritten after route, and, under the ACL, an
// outcome written by hand with no proof behind it. The ACL off keeps only
// the digest's binding.
func TestRetroRoutedOutcomeBound(t *testing.T) {
	b, ctx := retroWorld(t)
	aclOn(b)
	a := propose(t, b, ctx, retroRec("tr", "one", "two"))
	q1 := retroQuestion(t, b, ctx, a.AskID, 1)
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", a.AskID, "p1", "yes", RetroQuestionDigest(q1)); err != nil {
		t.Fatal(err)
	}
	answer(t, b, ctx, a.AskID, 2, "no")
	if _, err := b.RetroRoute(ctx, "tr"); err != nil {
		t.Fatal(err)
	}
	rec, _ := b.Retro(ctx, "tr")
	if o := rec.Outcomes[0]; o.Outcome != OutcomeAccepted || o.Digest != RetroQuestionDigest(q1) {
		t.Fatalf("route's accepted outcome %+v, want its digest", o)
	}
	if rec.Outcomes[1].Digest != "" {
		t.Errorf("a rejected row recorded a digest: %+v", rec.Outcomes[1])
	}
	if err := b.RetroAccepted(ctx, rec, 1); err != nil {
		t.Fatalf("the approved row: %v", err)
	}
	raw, _ := b.r.HGet(ctx, RetrosKey(b.project), "tr").Result()
	rewrite := func(f func(*RetroRecord)) RetroRecord {
		t.Helper()
		var r RetroRecord
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		f(&r)
		nb, _ := json.Marshal(r)
		b.r.HSet(ctx, RetrosKey(b.project), "tr", nb)
		return r
	}
	// The row rewritten after route: not accepted any more.
	r := rewrite(func(r *RetroRecord) { r.Rows[0].Change = "replacement text never shown to the person" })
	if err := b.RetroAccepted(ctx, r, 1); err == nil || !strings.Contains(err.Error(), "changed after") {
		t.Fatalf("a row rewritten after route: %v", err)
	}
	// Its outcome's digest rewritten to match: the proof still holds the
	// text shown, so nothing passes under the ACL.
	r = rewrite(func(r *RetroRecord) {
		r.Rows[0].Change = "replacement text never shown to the person"
		q, _ := retroQuestionNow(*r, 1)
		r.Outcomes[0].Digest = RetroQuestionDigest(q)
	})
	if err := b.RetroAccepted(ctx, r, 1); err == nil {
		t.Fatal("a rewritten row with a rewritten digest passed under the ACL")
	}
	// The rejected row written accepted by hand: no proof, refused.
	r = rewrite(func(r *RetroRecord) {
		q, _ := retroQuestionNow(*r, 2)
		r.Outcomes[1] = RetroOutcome{N: 2, Outcome: OutcomeAccepted, Entry: "1-0", Digest: RetroQuestionDigest(q)}
	})
	if err := b.RetroAccepted(ctx, r, 2); err == nil {
		t.Fatal("an outcome written accepted by hand passed under the ACL")
	}
	if err := b.RetroAccepted(ctx, r, 3); err == nil {
		t.Fatal("a row the retro does not hold")
	}
	// The ACL off: the digest still binds the row; the rest is trust (Q1).
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	r = rewrite(func(r *RetroRecord) { r.Rows[0].Change = "replacement text never shown to the person" })
	if err := b.RetroAccepted(ctx, r, 1); err == nil || !strings.Contains(err.Error(), "changed after") {
		t.Fatalf("ACL off, a row rewritten after route: %v", err)
	}
	b.r.HSet(ctx, RetrosKey(b.project), "tr", raw)
	if err := b.RetroAccepted(ctx, rec, 1); err != nil {
		t.Fatalf("ACL off, the approved row: %v", err)
	}
	// An outcome from before this build (no digest) is bound to nothing.
	old := rec
	old.Outcomes = append([]RetroOutcome(nil), rec.Outcomes...)
	old.Outcomes[0].Digest = ""
	if err := b.RetroAccepted(ctx, old, 1); err == nil || !strings.Contains(err.Error(), "no digest") {
		t.Fatalf("an accepted outcome with no digest: %v", err)
	}
	// A row routed rejected, with its text's digest on it: still not accepted.
	rej := rec
	rej.Outcomes = append([]RetroOutcome(nil), rec.Outcomes...)
	q2, _ := retroQuestionNow(rec, 2)
	rej.Outcomes[1].Digest = RetroQuestionDigest(q2)
	if err := b.RetroAccepted(ctx, rej, 2); err == nil || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("a rejected outcome: %v", err)
	}
}

// security N1 on baca405e: a decoy record naming the same ask (an earlier
// created_at, the same rows) cannot take the person's yes; busmon's yes is
// refused while two records name one ask.
func TestRetroYesRefusesTwoRecordsOnOneAsk(t *testing.T) {
	b, ctx := retroWorld(t)
	aclOn(b)
	s := propose(t, b, ctx, retroRec("ts", "one"))
	q := retroQuestion(t, b, ctx, s.AskID, 1)
	decoy := s
	decoy.Task, decoy.CreatedAt = "tdecoy", s.CreatedAt-1000
	db, _ := json.Marshal(decoy)
	b.r.HSet(ctx, RetrosKey(b.project), "tdecoy", db)
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", s.AskID, "p1", "yes", RetroQuestionDigest(q)); err == nil || !strings.Contains(err.Error(), "more than one retro") {
		t.Fatalf("two records on one ask: %v", err)
	}
	if keys, _ := b.r.Keys(ctx, b.project+":retroyes:*").Result(); len(keys) != 0 {
		t.Fatalf("a proof written: %v", keys)
	}
	for _, task := range []string{"ts", "tdecoy"} {
		if _, err := b.RetroApproved(ctx, task, 1); err == nil {
			t.Errorf("%s approved", task)
		}
	}
	b.r.HDel(ctx, RetrosKey(b.project), "tdecoy")
	if _, _, err := b.TypedRetroApproval(ctx, "charlie", s.AskID, "p1", "yes", RetroQuestionDigest(q)); err != nil {
		t.Fatalf("the decoy gone: %v", err)
	}
	if _, err := b.RetroApproved(ctx, "ts", 1); err != nil {
		t.Fatal(err)
	}
}
