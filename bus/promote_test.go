package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const (
	prSha  = "4aa07cdd0123456789abcdef0123456789abcdef"
	prSha2 = "9bb18dee0123456789abcdef0123456789abcdef"
)

var prCheck = []string{"62 packages ok", "release gate ok", "update from v0.35 ok"}

// prOpen is master's proposal of prSha, its ask id.
func prOpen(t *testing.T, b *Bus, sha string) string {
	t.Helper()
	id, err := b.ProposePromotion(context.Background(), sha, 122, prCheck)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// prAsk is ask id as read back.
func prAsk(t *testing.T, b *Bus, id string) Ask {
	t.Helper()
	all, err := b.Asks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("no ask %s", id)
	return Ask{}
}

// The proposal: the ask from master, one question promote-<16 hex>, and the
// master-only record that busmon and approved read; refusals write nothing.
func TestProposePromotion(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	long := strings.Repeat("x", PromoteLineMax+1)
	many := make([]string, PromoteCheckMax+1)
	for i := range many {
		many[i] = "ok"
	}
	for _, c := range []struct {
		sha   string
		count int
		check []string
	}{
		{prSha[:12], 3, prCheck}, {strings.ToUpper(prSha), 3, prCheck}, {"", 3, prCheck},
		{prSha, 0, prCheck}, {prSha, -1, prCheck},
		{prSha, 3, nil}, {prSha, 3, many}, {prSha, 3, []string{long}},
		{prSha, 3, []string{"ok", "bad \x1b[31m red"}}, {prSha, 3, []string{"two\nlines"}}, {prSha, 3, []string{"  "}},
	} {
		if _, err := b.ProposePromotion(ctx, c.sha, c.count, c.check); err == nil {
			t.Errorf("%q %d %q: no refusal", c.sha, c.count, c.check)
		}
	}
	if _, ok, err := b.PromoteOpen(ctx); err != nil || ok {
		t.Fatalf("a refused proposal wrote a record: %v %v", ok, err)
	}
	if n := cmdLen(t, b); n != 0 {
		t.Fatalf("a refused proposal wrote %d entries", n)
	}
	id := prOpen(t, b, prSha)
	rec, ok, err := b.PromoteOpen(ctx)
	if err != nil || !ok {
		t.Fatalf("no record: %v %v", ok, err)
	}
	if rec.Ask != id || rec.Sha != prSha || rec.Count != 122 || strings.Join(rec.Check, "|") != strings.Join(prCheck, "|") || rec.At <= 0 {
		t.Fatalf("record %+v", rec)
	}
	a := prAsk(t, b, id)
	if a.From != "master" || a.State != "open" || len(a.Questions) != 1 {
		t.Fatalf("ask %+v", a)
	}
	q := a.Questions[0]
	if q.ID != PromoteQID(prSha) || q.ID != "promote-4aa07cdd01234567" || !PromoteQuestion(q.ID) {
		t.Fatalf("question id %q", q.ID)
	}
	if q.Question != "Promote dev 4aa07cdd to main ?" {
		t.Fatalf("question %q", q.Question)
	}
}

// A second proposal replaces master's open promotion ask and the record: the
// old ask is no longer open, and its id is no longer the record's.
func TestProposePromotionReplaces(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	old := prOpen(t, b, prSha)
	id := prOpen(t, b, prSha2)
	if id == old {
		t.Fatal("the same ask id")
	}
	if s := prAsk(t, b, old).State; s == "open" {
		t.Fatalf("the old ask is still open")
	}
	rec, _, _ := b.PromoteOpen(ctx)
	if rec.Ask != id || rec.Sha != prSha2 {
		t.Fatalf("record %+v", rec)
	}
}

// Master's other open ask is never replaced by a proposal: refused, nothing
// written.
func TestProposePromotionKeepsMastersOtherAsk(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	other, _, err := b.Ask(ctx, AskDef{From: "master", Title: "lot 1", Questions: []AskQuestion{{ID: "q1", Header: "Lot", Question: "Merge lot 1?",
		Options: []AskOption{{Label: "yes"}, {Label: "no"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ProposePromotion(ctx, prSha, 3, prCheck); err == nil {
		t.Fatal("master's other open ask was replaced")
	}
	if _, ok, _ := b.PromoteOpen(ctx); ok {
		t.Fatal("a record was written")
	}
	if s := prAsk(t, b, other).State; s != "open" {
		t.Fatalf("master's ask is %s", s)
	}
	// Nor when the record names a promotion that is over.
	if err := b.r.HSet(ctx, PromoteOpenKey(b.project), "ask", "1-0", "sha", prSha, "count", 3, "check", "ok", "at", 1).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ProposePromotion(ctx, prSha2, 3, prCheck); err == nil || prAsk(t, b, other).State != "open" {
		t.Fatalf("master's other open ask was replaced: %v", err)
	}
}

// The person's yes: the answer, the proof holding the sha, the typed reply to
// master and an audit line, in one script that re-reads the open record.
func TestTypedPromotionApproval(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	for _, c := range []struct{ person, ask, sha string }{
		{"Bad Name", id, prSha}, {"", id, prSha}, {"charlie", "", prSha}, {"charlie", id, prSha[:12]}, {"charlie", id, ""},
	} {
		if _, err := b.TypedPromotionApproval(ctx, c.person, c.ask, c.sha); err == nil {
			t.Errorf("%+v: no refusal", c)
		}
	}
	before := cmdLen(t, b)
	reply, err := b.TypedPromotionApproval(ctx, "charlie", id, prSha)
	if err != nil {
		t.Fatal(err)
	}
	if cmdLen(t, b) != before+1 {
		t.Fatal("not one reply")
	}
	e := cmdEntries(t, b)
	last := e[len(e)-1]
	for k, v := range map[string]string{"from": "charlie", "target": "master", "type": "reply", "ref": id, "human": "yes", "typed": "yes", "said": "yes", "qid": PromoteQID(prSha)} {
		if last[k] != v {
			t.Errorf("reply %s = %v, want %s", k, last[k], v)
		}
	}
	if reply == "" {
		t.Error("no reply id")
	}
	p, err := b.r.HGetAll(ctx, PromoteYesKey(b.project, id)).Result()
	if err != nil {
		t.Fatal(err)
	}
	if p["sha"] != prSha || p["choice"] != "yes" || p["by"] != "charlie" || p["qid"] != PromoteQID(prSha) {
		t.Fatalf("proof %v", p)
	}
	if s := prAsk(t, b, id).State; s != "answered" {
		t.Fatalf("the ask is %s", s)
	}
	found := false
	all, _ := b.AuditEntries(ctx, 0)
	for _, a := range all {
		found = found || a.Action == "promotion-approval" && a.Actor == "charlie" && a.Outcome == AuditOK && strings.Contains(a.Detail, prSha)
	}
	if !found {
		t.Fatal("no audit line")
	}
}

// The yes is refused, and nothing is written, unless the open record names
// this ask and this sha: another sha, an agent's look-alike ask, no record.
func TestTypedPromotionApprovalBoundToTheRecord(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	look, _, err := b.Ask(ctx, AskDef{From: "coder", Title: "Promote", Questions: []AskQuestion{{ID: PromoteQID(prSha2), Header: "Promotion",
		Question: "Promote dev 9bb18dee to main ?", Options: []AskOption{{Label: "yes"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	before := cmdLen(t, b)
	for _, c := range []struct{ ask, sha string }{{id, prSha2}, {look, prSha2}, {look, prSha}} {
		if _, err := b.TypedPromotionApproval(ctx, "charlie", c.ask, c.sha); err == nil {
			t.Errorf("%s %s: no refusal", c.ask, c.sha[:8])
		}
		if n, _ := b.r.Exists(ctx, PromoteYesKey(b.project, c.ask)).Result(); n != 0 {
			t.Errorf("%s: a proof was written", c.ask)
		}
	}
	if cmdLen(t, b) != before {
		t.Fatal("a refused yes wrote an entry")
	}
	if s := prAsk(t, b, id).State; s != "open" {
		t.Fatalf("master's ask is %s", s)
	}
	// No record at all (master never proposed, or approved already used it).
	b.r.Del(ctx, PromoteOpenKey(b.project))
	if _, err := b.TypedPromotionApproval(ctx, "charlie", id, prSha); err == nil {
		t.Fatal("a yes with no open record")
	}
}

// With the broker ACL off nothing is proven: refused before any write.
func TestTypedPromotionApprovalACLOff(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	before := cmdLen(t, b)
	if _, err := b.TypedPromotionApproval(ctx, "charlie", id, prSha); !errors.Is(err, ErrMergeACLOff) {
		t.Fatalf("err %v", err)
	}
	if cmdLen(t, b) != before {
		t.Fatal("written")
	}
	if _, err := b.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrMergeACLOff) {
		t.Fatalf("approved: %v", err)
	}
}

// Approved passes once: the argument's sha, the record's and the proof's are
// one, the proof's ask the record's; then the record is gone and the ask is
// used (promote-noperm: the person's proof stays, master never deletes it).
func TestPromotionApprovedPassesOnce(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	if _, err := b.TypedPromotionApproval(ctx, "charlie", id, prSha); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ sha, ref string }{{prSha2, id}, {prSha, "1-0"}, {prSha[:12], id}, {prSha, ""}} {
		if _, err := b.PromotionApproved(ctx, "master", c.sha, c.ref); !errors.Is(err, ErrPromoteNoApproval) {
			t.Errorf("%q %q: %v", c.sha, c.ref, err)
		}
	}
	rec, err := b.PromotionApproved(ctx, "master", prSha, id)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Sha != prSha || rec.Ask != id || rec.Count != 122 {
		t.Fatalf("record %+v", rec)
	}
	if _, ok, _ := b.PromoteOpen(ctx); ok {
		t.Fatal("the record is still open")
	}
	if _, err := b.r.ZScore(ctx, PromoteUsedKey(b.project), id).Result(); err != nil {
		t.Fatalf("the ask is not recorded used: %v", err)
	}
	if _, err := b.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrPromoteNoApproval) {
		t.Fatalf("a second use: %v", err)
	}
}

// Approved needs busmon's proof: a typed reply alone, a proof for another
// sha, a proof that is not a yes, each refused, the record kept.
func TestPromotionApprovedNeedsTheProof(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	if _, err := b.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrPromoteNoApproval) {
		t.Fatalf("no proof: %v", err)
	}
	for _, p := range []map[string]any{
		{"sha": prSha2, "choice": "yes", "by": "charlie"},
		{"sha": prSha, "choice": "no", "by": "charlie"},
		{"choice": "yes", "by": "charlie"},
	} {
		b.r.Del(ctx, PromoteYesKey(b.project, id))
		b.r.HSet(ctx, PromoteYesKey(b.project, id), p)
		if _, err := b.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrPromoteNoApproval) {
			t.Errorf("%v: %v", p, err)
		}
	}
	if _, ok, _ := b.PromoteOpen(ctx); !ok {
		t.Fatal("a refusal dropped the record")
	}
	// The open record rewritten to another sha after the yes (master's own
	// re-proposal): the yes was for the old one.
	b.r.HSet(ctx, PromoteYesKey(b.project, id), map[string]any{"sha": prSha, "choice": "yes", "by": "charlie"})
	b.r.HSet(ctx, PromoteOpenKey(b.project), "sha", prSha2)
	if _, err := b.PromotionApproved(ctx, "master", prSha, id); !errors.Is(err, ErrPromoteNoApproval) {
		t.Fatalf("record moved: %v", err)
	}
}

// Only busmon writes the person's promotion yes (the dialog): no agentbus
// verb reaches it.
func TestOnlyBusmonWritesPromotionApprovals(t *testing.T) {
	if got := busmonOnlyCallers(t, "..", "TypedPromotionApproval"); len(got) != 0 {
		t.Fatalf("only busmon writes the person's promotion yes; called from %v", got)
	}
}

// The ACL lists: the record master's alone, the proof the person's alone.
func TestPromoteACL(t *testing.T) {
	if !aclMasterOnly["promote:open"] || keyKinds["promote:open"] != KeyRuntime {
		t.Error("promote:open is not a master-only runtime kind")
	}
	if !aclMasterOnly["promote:used"] || keyKinds["promote:used"] != KeyRuntime {
		t.Error("promote:used is not a master-only runtime kind")
	}
	if !aclPersonOnly["promoteyes:*"] || keyKinds["promoteyes:*"] != KeyRuntime {
		t.Error("promoteyes:* is not a person-only runtime kind")
	}
	has := func(role, rule string) bool {
		for _, r := range ACLRules(role) {
			if r == rule {
				return true
			}
		}
		return false
	}
	for _, role := range []string{ACLAgent, ACLDispatcher, ACLConcierge} {
		if has(role, "~*:promote:open") {
			t.Errorf("%s writes promote:open", role)
		}
		if has(role, "~*:promote:used") {
			t.Errorf("%s writes promote:used", role)
		}
	}
	for _, role := range []string{ACLAgent, ACLMaster, ACLDispatcher} {
		if has(role, "~*:promoteyes:*") {
			t.Errorf("%s writes promoteyes:*", role)
		}
	}
	if !has(ACLMaster, "~*:promote:open") || !has(ACLMaster, "~*:promote:used") {
		t.Error("master cannot write promote:open and promote:used")
	}
}

// The record's sha is compared in the answer script itself (foureyes F2): a
// sha whose first 16 hex are the record's (the same question id) but whose
// tail differs is refused, no proof written, the ask still open.
func TestTypedPromotionApprovalComparesTheWholeSha(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	twin := prSha[:16] + "ffffffffffffffffffffffff"
	if PromoteQID(twin) != PromoteQID(prSha) {
		t.Fatal("not the same question id")
	}
	before := cmdLen(t, b)
	if _, err := b.TypedPromotionApproval(ctx, "charlie", id, twin); !errors.Is(err, ErrAskRefused) || !strings.Contains(err.Error(), "not master's open promotion") {
		t.Fatalf("err %v", err)
	}
	if n, _ := b.r.Exists(ctx, PromoteYesKey(b.project, id)).Result(); n != 0 || cmdLen(t, b) != before {
		t.Fatal("written")
	}
	if s := prAsk(t, b, id).State; s != "open" {
		t.Fatalf("the ask is %s", s)
	}
}

// A promotion's question is never answered without the proof (foureyes F1,
// the bus's own refusal): Answer, whoever calls it, refuses a promote-
// question, master's or a look-alike, and writes nothing.
func TestPromotionNotAnsweredPlainly(t *testing.T) {
	b := dialMerge(t)
	ctx := context.Background()
	id := prOpen(t, b, prSha)
	before := cmdLen(t, b)
	if _, _, err := b.Answer(ctx, id, PromoteQID(prSha), "charlie", "yes", ""); !errors.Is(err, ErrAskRefused) {
		t.Fatalf("choice: %v", err)
	}
	if _, _, err := b.Answer(ctx, id, PromoteQID(prSha), "charlie", "", "yes"); !errors.Is(err, ErrAskRefused) {
		t.Fatalf("text: %v", err)
	}
	if cmdLen(t, b) != before || prAsk(t, b, id).State != "open" {
		t.Fatal("answered")
	}
	// The typed yes still passes afterwards.
	if _, err := b.TypedPromotionApproval(ctx, "charlie", id, prSha); err != nil {
		t.Fatal(err)
	}
}
