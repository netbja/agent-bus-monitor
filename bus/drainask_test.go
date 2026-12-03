package bus

import (
	"context"
	"strings"
	"testing"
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
	if _, _, err := b.Answer(ctx, id2, qid2, "charlie", DrainYesUnknown, ""); err != nil {
		t.Fatal(err)
	}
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
	if _, _, err := b.Answer(ctx, id, def.Questions[0].ID, "charlie", DrainYes, ""); err != nil {
		t.Fatal(err)
	}
	// Its expiry passed: the next script's sweep would drop it.
	b.r.HSet(ctx, AsksKey(b.project), id+"|e", "1")
	if err := b.KeepDrainAsk(ctx, id); err != nil {
		t.Fatal(err)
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
