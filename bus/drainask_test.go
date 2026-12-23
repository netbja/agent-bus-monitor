package bus

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// quiet-update-drain §3, §4 (spec
// docs/superpowers/specs/2026-11-30-quiet-update-drain-design.md): the
// question id binds the project, the target build and the tag; the ask comes
// from updater, a reserved sender; a newer ask replaces the open one.

func TestDrainQID(t *testing.T) {
	a := DrainQID("demo", "v0.36.0+abc", "v0.36.0")
	if !strings.HasPrefix(a, "drain-") || len(a) != len("drain-")+16 || !ValidName(a) {
		t.Fatalf("qid %q: want drain-<16 hex>, a valid question id", a)
	}
	for name, other := range map[string]string{
		"another project": DrainQID("demo2", "v0.36.0+abc", "v0.36.0"),
		"another build":   DrainQID("demo", "v0.36.0+abd", "v0.36.0"),
		"another tag":     DrainQID("demo", "v0.36.0+abc", "v0.36.1"),
		// the NUL separator: no shift of a byte between fields collides
		"a shifted field": DrainQID("demo", "v0.36.0+ab", "cv0.36.0"),
	} {
		if other == a {
			t.Errorf("%s: same qid %q", name, a)
		}
	}
	if DrainQID("demo", "v0.36.0+abc", "v0.36.0") != a {
		t.Error("not deterministic")
	}
}

func TestUpdaterSenderReserved(t *testing.T) {
	for _, n := range []string{SystemSender, RetroSender, UpdaterSender} {
		if !ReservedSender(n) || !SystemTarget(n) {
			t.Errorf("%s: not reserved", n)
		}
	}
	if UpdaterSender != "updater" {
		t.Fatalf("UpdaterSender = %q", UpdaterSender)
	}
	for _, n := range []string{"master", "coder", PeopleTarget} {
		if ReservedSender(n) {
			t.Errorf("%s: reserved as a sender", n)
		}
	}
}

func drainAgents(n int) []DrainAgent {
	out := []DrainAgent{{Name: "master", Build: "v0.35.2+aaa"}, {Name: "reviewer-codex", Build: "v0.35.2+aaa", Unknown: true}}
	for i := 0; len(out) < n; i++ {
		out = append(out, DrainAgent{Name: "agent" + strings.Repeat("x", 20) + string(rune('a'+i%26)) + strings.Repeat("y", i/26), Build: "v0.35.2+aaa", Unknown: true})
	}
	return out
}

func TestDrainAskDef(t *testing.T) {
	d := DrainAskDef("demo", "v0.36.0+abc", "v0.36.0", drainAgents(2))
	if err := ValidateAskDef(d); err != nil {
		t.Fatal(err)
	}
	if d.From != UpdaterSender || d.Title != "Move demo's agents to v0.36.0" || len(d.Questions) != 1 {
		t.Fatalf("def %+v", d)
	}
	q := d.Questions[0]
	if q.ID != DrainQID("demo", "v0.36.0+abc", "v0.36.0") || q.Header != "Drain" {
		t.Fatalf("question %+v", q)
	}
	labels := []string{}
	for _, o := range q.Options {
		labels = append(labels, o.Label)
	}
	if strings.Join(labels, "|") != DrainYes+"|"+DrainYesUnknown+"|"+DrainNo || !q.Options[0].Recommended {
		t.Fatalf("options %+v", q.Options)
	}
	if len(DrainYesUnknown) != 50 {
		t.Errorf("the second label has %d characters, the spec's 50", len(DrainYesUnknown))
	}
	for _, want := range []string{"master (v0.35.2+aaa)", "reviewer-codex (v0.35.2+aaa)"} {
		if !strings.Contains(q.Context, want) {
			t.Errorf("context %q lacks %q", q.Context, want)
		}
	}
	two := q.Options[1].Description
	if !strings.Contains(two, "reviewer-codex") || strings.Contains(two, "master") || !strings.Contains(two, "their background shells are killed when they move") {
		t.Errorf("option 2 description %q: names the unknown agents only, and warns", two)
	}
	// Many agents: every field within its limit, the rest counted.
	big := DrainAskDef("demo", "v0.36.0+abc", "v0.36.0", drainAgents(200))
	if err := ValidateAskDef(big); err != nil {
		t.Fatalf("200 agents: %v", err)
	}
	bq := big.Questions[0]
	if utf8.RuneCountInString(bq.Context) > askMaxContext || !strings.Contains(bq.Context, "more") {
		t.Errorf("context of 200 agents: %d runes, %q", utf8.RuneCountInString(bq.Context), bq.Context[len(bq.Context)-40:])
	}
	if !strings.Contains(bq.Options[1].Description, "and ") || !strings.Contains(bq.Options[1].Description, " more") {
		t.Errorf("option 2 of 200 agents: %q", bq.Options[1].Description)
	}
	// None unknown: the second option still says so.
	none := DrainAskDef("demo", "b", "v1", []DrainAgent{{Name: "master", Build: "a"}})
	if err := ValidateAskDef(none); err != nil || !strings.Contains(none.Questions[0].Options[1].Description, "no agent's background state is unknown") {
		t.Errorf("none unknown: %v %q", err, none.Questions[0].Options[1].Description)
	}
}

// dev-review D.2: an agent whose conversation cannot be resumed stays, whichever
// yes is given, and the ask says so; the second yes never says that it moves
// one, its background unknown or not.
func TestDrainAskDefNoResume(t *testing.T) {
	def := func(agents ...DrainAgent) AskQuestion {
		t.Helper()
		d := DrainAskDef("demo", "b", "v1", agents)
		if err := ValidateAskDef(d); err != nil {
			t.Fatal(err)
		}
		q := d.Questions[0]
		if !strings.Contains(q.Context, "Each is moved only when idle, and its conversation resumes; one whose conversation cannot be resumed stays.") ||
			!strings.Contains(q.Options[0].Description, "conversation cannot be resumed, stays") {
			t.Fatalf("%q\n%q", q.Context, q.Options[0].Description)
		}
		return q
	}
	codex, coder := DrainAgent{Name: "reviewer-codex", Build: "a", Unknown: true, NoResume: true}, DrainAgent{Name: "coder", Build: "a", Unknown: true}
	if two := def(codex, coder).Options[1].Description; !strings.HasPrefix(two, "Also moves coder: ") || strings.Contains(two, "reviewer-codex") || !strings.Contains(two, "one whose conversation cannot be resumed stays") {
		t.Errorf("one of each: %q", two)
	}
	if two := def(codex).Options[1].Description; strings.Contains(two, "moves") || strings.Contains(two, "no agent's background state is unknown") || !strings.Contains(two, "can be resumed either, so it stays") {
		t.Errorf("only one that cannot resume: %q", two)
	}
	if err := ValidateAskDef(DrainAskDef("demo", "b", "v1", slices.Repeat([]DrainAgent{coder}, 200))); err != nil {
		t.Errorf("200 agents: %v", err)
	}
}

// One open ask per project from updater: a newer install's ask replaces it,
// its qid differs, so the old answer cannot carry over and a yes to the old
// one approves nothing for the new build.
func TestDrainAskOpenedAndApproved(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	old := DrainAskDef(b.project, "v1+a", "v1", drainAgents(2))
	id1, err := b.OpenDrainAsk(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	qid1 := old.Questions[0].ID
	if c, err := b.DrainChoice(ctx, id1, qid1); err != nil || c != "" {
		t.Fatalf("unanswered: %q %v", c, err)
	}
	if _, err := b.DrainApproved(ctx, id1, "v1+a", "v1"); err == nil {
		t.Fatal("unanswered: approved")
	}
	// A newer install: the open ask is replaced.
	nw := DrainAskDef(b.project, "v2+b", "v2", drainAgents(2))
	id2, err := b.OpenDrainAsk(ctx, nw)
	if err != nil || id2 == id1 {
		t.Fatalf("replace: %q %v", id2, err)
	}
	asks, err := b.Asks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range asks {
		if a.ID == id1 && (a.State != "replaced" || a.ReplacedBy != id2) {
			t.Errorf("the old ask: %+v", a)
		}
	}
	// The old one is answered nowhere: its question is gone from the new ask.
	if _, _, err := b.Answer(ctx, id2, qid1, "charlie", DrainYes, ""); err == nil {
		t.Error("the old qid answered on the new ask")
	}
	qid2 := nw.Questions[0].ID
	drainYesT(t, b, id2, qid2, DrainYesUnknown)
	if c, err := b.DrainChoice(ctx, id2, qid2); err != nil || c != DrainYesUnknown {
		t.Fatalf("typed second option: %q %v", c, err)
	}
	if c, err := b.DrainApproved(ctx, id2, "v2+b", "v2"); err != nil || c != DrainYesUnknown {
		t.Fatalf("approved: %q %v", c, err)
	}
	for name, c := range map[string]struct{ build, tag string }{
		"another build": {"v2+c", "v2"},
		"another tag":   {"v2+b", "v2.1"},
		"the old one":   {"v1+a", "v1"},
	} {
		if _, err := b.DrainApproved(ctx, id2, c.build, c.tag); err == nil || !strings.Contains(err.Error(), "is not the drain of") {
			t.Errorf("%s: %v, want not the drain of this build", name, err)
		}
	}
	// The newest ask from updater is found for the health check.
	if a, c, err := b.DrainApprovalNow(ctx, "v2+b", "v2"); err != nil || a != id2 || c != DrainYesUnknown {
		t.Errorf("approval now: %q %q %v", a, c, err)
	}
	if _, _, err := b.DrainApprovalNow(ctx, "v3+d", "v3"); err == nil {
		t.Error("approval now for another build: approved")
	}
	// An answered ask leaves the slot free: the next install opens anew.
	id3, err := b.OpenDrainAsk(ctx, DrainAskDef(b.project, "v3+d", "v3", drainAgents(1)))
	if err != nil || id3 == id2 {
		t.Fatalf("after an answer: %q %v", id3, err)
	}
	q3 := DrainQID(b.project, "v3+d", "v3")
	if _, _, err := b.Answer(ctx, id3, q3, "charlie", DrainNo, ""); err != nil {
		t.Fatal(err)
	}
	if c, err := b.DrainChoice(ctx, id3, q3); err != nil || c != DrainNo {
		t.Errorf("No: %q %v", c, err)
	}
	if _, err := b.DrainApproved(ctx, id3, "v3+d", "v3"); err == nil {
		t.Error("No: approved")
	}
}

func TestDrainApprovedRefusals(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	// An ask from another sender with the same question: not the updater's.
	def := DrainAskDef(b.project, "v1+a", "v1", drainAgents(1))
	def.From = "master"
	id, _, err := b.Ask(ctx, def, "")
	if err != nil {
		t.Fatal(err)
	}
	qid := def.Questions[0].ID
	if _, _, err := b.Answer(ctx, id, qid, "charlie", DrainYes, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil || !strings.Contains(err.Error(), "updater") {
		t.Errorf("master's ask: %v", err)
	}
	// Answered by updater itself: never a yes.
	u := DrainAskDef(b.project, "v1+a", "v1", drainAgents(1))
	uid, err := b.OpenDrainAsk(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, uid, qid, UpdaterSender, DrainYes, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DrainApproved(ctx, uid, "v1+a", "v1"); err == nil {
		t.Error("answered by updater: approved")
	}
	if c, err := b.DrainChoice(ctx, uid, qid); err != nil || c != "" {
		t.Errorf("answered by updater: choice %q %v, want none", c, err)
	}
	if _, err := b.DrainApproved(ctx, "0-1", "v1+a", "v1"); err == nil {
		t.Error("no such ask: approved")
	}
	// A reply to updater's ask goes to people, waking nobody.
	evs, err := b.Thread(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		if e.Type == CmdReply {
			found = true
			if e.Target != PeopleTarget {
				t.Errorf("reply to %s, want people", e.Target)
			}
		}
	}
	if !found {
		t.Error("no reply entry")
	}
}

// Q2: a yes holds until a newer install. An answered ask's record is swept
// askRetention after the answer, and the gate needs it (who asked), so the
// updater keeps it while the drain is pending: KeepDrainAsk pushes its
// expiry out, only for updater's answered ask.
func TestKeepDrainAsk(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	def := DrainAskDef(b.project, "v1+a", "v1", drainAgents(1))
	id, err := b.OpenDrainAsk(ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.KeepDrainAsk(ctx, id); err == nil {
		t.Error("an open ask kept")
	}
	drainYesT(t, b, id, def.Questions[0].ID, DrainYes)
	// Its expiry passed: the next script's sweep would drop it; its proof
	// is near its end.
	b.r.HSet(ctx, AsksKey(b.project), id+"|e", "1")
	b.r.PExpire(ctx, DrainYesKey(b.project, id), time.Second)
	if err := b.KeepDrainAsk(ctx, id); err != nil {
		t.Fatal(err)
	}
	if ttl, err := b.r.PTTL(ctx, DrainYesKey(b.project, id)).Result(); err != nil || ttl < time.Hour {
		t.Fatalf("the proof not kept: %v %v", ttl, err)
	}
	if _, err := b.OpenDrainAsk(ctx, DrainAskDef(b.project, "v2+b", "v2", drainAgents(1))); err != nil { // a script that sweeps
		t.Fatal(err)
	}
	if c, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err != nil || c != DrainYes {
		t.Fatalf("kept ask: %q %v", c, err)
	}
	// Not kept: swept, and the gate refuses (fail closed).
	b.r.HSet(ctx, AsksKey(b.project), id+"|e", "1")
	if _, err := b.OpenDrainAsk(ctx, DrainAskDef(b.project, "v3+c", "v3", drainAgents(1))); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil {
		t.Error("a swept ask approved")
	}
	// Another sender's answered ask is never kept.
	m := DrainAskDef(b.project, "v1+a", "v1", drainAgents(1))
	m.From = "master"
	mid, _, err := b.Ask(ctx, m, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, mid, m.Questions[0].ID, "charlie", DrainYes, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.KeepDrainAsk(ctx, mid); err == nil {
		t.Error("master's ask kept")
	}
	if err := b.KeepDrainAsk(ctx, "0-1"); err == nil {
		t.Error("no such ask kept")
	}
}

// drainYesT is the person's typed yes in busmon (TypedDrainApproval), the
// ACL taken as enforced: the test broker's default user is on.
func drainYesT(t *testing.T, b *Bus, id, qid, choice string) {
	t.Helper()
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	if _, _, err := b.TypedDrainApproval(context.Background(), "charlie", id, qid, choice); err != nil {
		t.Fatal(err)
	}
}

// Security F1 on quiet-update-drain-build: an answer and a typed-looking
// reply are writable by any agent; the gate and the tick also need busmon's
// proof, matching the answer's question, choice and person, with the ACL
// on. TypedDrainApproval refuses what is no yes to updater's drain ask.
func TestDrainYesProof(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	def := DrainAskDef(b.project, "v1+a", "v1", drainAgents(1))
	open := func() (string, string) {
		id, err := b.OpenDrainAsk(ctx, def)
		if err != nil {
			t.Fatal(err)
		}
		return id, def.Questions[0].ID
	}
	// The forged yes: the answer under the person's name, no proof.
	id, qid := open()
	if _, _, err := b.Answer(ctx, id, qid, "charlie", DrainYesUnknown, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil || !strings.Contains(err.Error(), "no proof") {
		t.Fatalf("forged: %v", err)
	}
	if c, err := b.DrainChoice(ctx, id, qid); err == nil || c != "" {
		t.Fatalf("forged, the tick: %q %v", c, err)
	}
	// A proof that names another choice or person proves nothing.
	for name, f := range map[string][]string{"choice": {"qid", qid, "choice", DrainYes, "by", "charlie"}, "person": {"qid", qid, "choice", DrainYesUnknown, "by", "delta"}, "question": {"qid", "drain-0", "choice", DrainYesUnknown, "by", "charlie"}} {
		b.r.Del(ctx, DrainYesKey(b.project, id))
		b.r.HSet(ctx, DrainYesKey(b.project, id), f)
		if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil {
			t.Errorf("a proof of another %s approved", name)
		}
	}
	// reviewer-codex on f1a98e73: the agent's answer lands first, then the
	// person's yes in busmon. The yes is refused and no proof is written:
	// the proof is written with the answer, in one script, or not at all.
	id, qid = open()
	if _, _, err := b.Answer(ctx, id, qid, "charlie", DrainYesUnknown, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedDrainApproval(ctx, "charlie", id, qid, DrainYesUnknown); err == nil {
		t.Fatal("the person's yes after a forged answer succeeded")
	}
	if n, _ := b.r.Exists(ctx, DrainYesKey(b.project, id)).Result(); n != 0 {
		t.Fatal("a proof written beside the forged answer")
	}
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil {
		t.Fatal("the forged answer approved")
	}
	// The proof holds the answer's question, choice and person.
	id, qid = open()
	if _, _, err := b.TypedDrainApproval(ctx, "delta", id, qid, DrainYesUnknown); err != nil {
		t.Fatal(err)
	}
	if p, _ := b.r.HGetAll(ctx, DrainYesKey(b.project, id)).Result(); p["qid"] != qid || p["choice"] != DrainYesUnknown || p["by"] != "delta" || p["at"] == "" {
		t.Fatalf("the proof: %v", p)
	}
	if ttl, _ := b.r.PTTL(ctx, DrainYesKey(b.project, id)).Result(); ttl < time.Hour {
		t.Fatalf("the proof's life: %v", ttl)
	}
	// The same drain asked again carries its question to the replacement:
	// a yes sent to the old id is refused (busmon follows replaced_by),
	// nothing written; on the replacement it proves.
	old, qid := open()
	cur, _ := open()
	if _, _, err := b.TypedDrainApproval(ctx, "charlie", old, qid, DrainYes); err == nil || !errors.Is(err, ErrAskRefused) {
		t.Fatalf("a yes to the replaced ask: %v", err)
	}
	if n, _ := b.r.Exists(ctx, DrainYesKey(b.project, old), DrainYesKey(b.project, cur)).Result(); n != 0 {
		t.Fatal("a proof written for a yes to the replaced ask")
	}
	if _, err := b.drainAnswer(ctx, cur, qid); err == nil {
		t.Fatal("the replacement answered by a refused yes")
	}
	drainYesT(t, b, cur, qid, DrainYes)
	if c, err := b.DrainApproved(ctx, cur, "v1+a", "v1"); err != nil || c != DrainYes {
		t.Fatalf("the replacement's yes: %q %v", c, err)
	}
	// A plain answer writes no proof.
	id, qid = open()
	if _, _, err := b.Answer(ctx, id, qid, "charlie", DrainNo, ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := b.r.Exists(ctx, DrainYesKey(b.project, id)).Result(); n != 0 {
		t.Fatal("a plain answer wrote a proof")
	}
	// busmon's yes approves; the ACL off refuses it, and an unknown probe.
	id, qid = open()
	drainYesT(t, b, id, qid, DrainYes)
	if c, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err != nil || c != DrainYes {
		t.Fatalf("the person's yes: %q %v", c, err)
	}
	if c, err := b.DrainChoice(ctx, id, qid); err != nil || c != DrainYes {
		t.Fatalf("the person's yes, the tick: %q %v", c, err)
	}
	b.SetMergeACLCheck(func(context.Context) error { return ErrMergeACLOff })
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); !errors.Is(err, ErrDrainACLOff) {
		t.Fatalf("the ACL off: %v", err)
	}
	b.SetMergeACLCheck(func(context.Context) error { return errors.New("probe failed") })
	if _, err := b.DrainApproved(ctx, id, "v1+a", "v1"); err == nil || !strings.Contains(err.Error(), "cannot tell") {
		t.Fatalf("an unknown probe: %v", err)
	}
	// No yes is written with the ACL unknown or off: no proof, no answer.
	for name, probe := range map[string]error{"unknown": errors.New("probe failed"), "off": ErrMergeACLOff} {
		b.SetMergeACLCheck(func(context.Context) error { return probe })
		fid, fqid := open()
		if _, _, err := b.TypedDrainApproval(ctx, "charlie", fid, fqid, DrainYes); err == nil || !strings.Contains(err.Error(), "broker ACL") {
			t.Errorf("written with the ACL %s: %v", name, err)
		}
		if n, _ := b.r.Exists(ctx, DrainYesKey(b.project, fid)).Result(); n != 0 {
			t.Errorf("a proof written with the ACL %s", name)
		}
		if _, err := b.drainAnswer(ctx, fid, fqid); err == nil {
			t.Errorf("answered with the ACL %s", name)
		}
	}
	b.SetMergeACLCheck(func(context.Context) error { return nil })
	// Refusals: No is no yes; another sender's ask; a bad name.
	id, qid = open()
	if _, _, err := b.TypedDrainApproval(ctx, "charlie", id, qid, DrainNo); err == nil {
		t.Error("No written as a yes")
	}
	m := def
	m.From = "master"
	mid, _, err := b.Ask(ctx, m, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.TypedDrainApproval(ctx, "charlie", mid, qid, DrainYes); err == nil {
		t.Error("master's ask proven")
	}
	if n, _ := b.r.Exists(ctx, DrainYesKey(b.project, mid)).Result(); n != 0 {
		t.Error("a proof written for master's ask")
	}
	if _, _, err := b.TypedDrainApproval(ctx, "Bad Name", id, qid, DrainYes); err == nil {
		t.Error("an invalid person")
	}
}
