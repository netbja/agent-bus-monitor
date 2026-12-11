package main

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// now-tab-readability, the person's six fixes to the Now tab (directive
// 1796503659315-0, from his screenshot).

// idOrSHA is what a row never shows: a bus id or a commit hash.
var idOrSHA = regexp.MustCompile(`\b\d{13}-\d+\b|\b[0-9a-f]*[0-9][0-9a-f]*[a-f][0-9a-f]*\b|\b[0-9a-f]*[a-f][0-9a-f]*[0-9][0-9a-f]*\b`)

func hasIDOrSHA(s string) bool {
	for _, w := range idOrSHA.FindAllString(s, -1) {
		if len(w) >= 7 || strings.Contains(w, "-") {
			return true
		}
	}
	return false
}

// (1) master down and a dispatcher escalation that names no task are
// system alerts: the health banner's, not a task row's.
func TestNowSystemAlerts(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	delete(in.agents, "master") // the pilot is down
	in.cmds = []bus.Event{{ID: msID(now.Add(-34 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Agent: "agentbus",
		Message: "agentbus: no snapshot, escalating; 20 waiting, oldest 1796430070578-0"}}
	in.requests = []request{{Task: "feat", Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder",
		Created: now.Add(-time.Hour), Accepted: now.Add(-time.Hour)}}
	m := nowOf(grouped(in))
	if r := nowRowOf(t, m, "master:down"); !r.System {
		t.Errorf("master down is not a system alert: %+v", r)
	}
	var esc nowRow
	for _, r := range m.Rows {
		if strings.HasPrefix(r.Key, "esc:") {
			esc = r
		}
	}
	if !esc.System || hasIDOrSHA(esc.Phrase) {
		t.Errorf("the escalation: system %v phrase %q", esc.System, esc.Phrase)
	}
	if r := nowRowOf(t, m, "task:feat"); r.System {
		t.Errorf("a task is a system alert: %+v", r)
	}
}

// (2) one row per task in plain words, with the next key that acts on it,
// and no id or SHA on the row.
func TestNowPlainWords(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	head := "3e5300de027f8b71a15dc73b13eb8ddec6da9678"
	in.requests = []request{
		{Task: "acl-sync-3", Owner: "coder2", State: "accepted", Tracked: true, From: "master", Target: "coder2",
			Created: now.Add(-4 * time.Hour), Accepted: now.Add(-3 * time.Hour)},
		{Task: "quota-fix", Owner: "qa", State: "blocked", Tracked: true, From: "master", Target: "qa",
			Created: now.Add(-time.Hour), BlockedReason: "waits on " + head[:8] + " (1796430070578-0)"},
		{Task: "lost", Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder",
			Created: now.Add(-time.Hour), Accepted: now.Add(-time.Hour), Availability: "missing"},
		{Task: "fresh", Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder",
			Created: now.Add(-time.Hour), Accepted: now.Add(-44 * time.Minute)},
		{Task: "queued", Owner: "docs", State: "requested", Tracked: true, From: "master", Target: "docs",
			Created: now.Add(-5 * time.Minute)},
	}
	m := nowOf(grouped(in))
	for _, c := range []struct{ key, phrase, action string }{
		{"task:acl-sync-3", "silent 3h since accept", "i nudge coder2"},
		{"task:quota-fix", "blocked: waits on", "i nudge qa"},
		{"task:lost", "message body lost", "i nudge coder"},
		{"task:fresh", "working, accepted 44m ago", "i reply coder"},
		{"task:queued", "queued for docs", "i reply docs"},
	} {
		r := nowRowOf(t, m, c.key)
		if !strings.HasPrefix(r.Phrase, c.phrase) || !strings.Contains(strings.Join(r.Actions, " "), c.action) {
			t.Errorf("%s: phrase %q actions %q, want %q and %q", c.key, r.Phrase, r.Actions, c.phrase, c.action)
		}
		for _, s := range []string{r.Subject, r.Phrase, r.State} {
			if hasIDOrSHA(s) {
				t.Errorf("%s shows an id or a SHA: %q", c.key, s)
			}
		}
	}
	// an ask and a merge name their own keys
	in.asks = []bus.Ask{{ID: "a1", From: "coder", Title: "which one?", State: "open", CreatedAt: now.Add(-time.Minute).UnixMilli(),
		Questions: []bus.AskQuestionState{{}}}}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head, Subjects: []string{"fresh"}, Approvers: []string{"foureyes"}}}}
	m = nowOf(grouped(in))
	if r := nowRowOf(t, m, "task:fresh"); !strings.Contains(strings.Join(r.Actions, " "), "m merge") {
		t.Errorf("a merge row's actions %q", r.Actions)
	}
	if r := nowRowOf(t, m, "ask:"+in.asks[0].ID); !strings.Contains(strings.Join(r.Actions, " "), "! answer") {
		t.Errorf("an ask row's actions %q", r.Actions)
	}
	// a plan task the person owns: nobody to nudge, its page
	in.plan = boardPlan(plan.Row{Task: plan.Task{ID: "notes", Title: "notes", Owner: plan.Person}, State: plan.Waiting})
	if r := nowRowOf(t, nowOf(grouped(in)), "plan:notes"); strings.Join(r.Actions, " ") != "v page" || r.Phrase != "your decision" {
		t.Errorf("the person's task: phrase %q actions %q", r.Phrase, r.Actions)
	}
}

// (4) a review says who it waits on, and moves to Needs attention when a
// reviewer has held its gate at the current head over 24 h. A review with
// no open gate and no verdict count is an unclosed review, in Needs
// attention whatever its age (the person's directive on the ui-agy audit,
// busmon-agy-fixes-1, over the earlier rule that kept it In progress); one
// the ledger counts (approved, waits merge) stays In progress.
func TestNowReviewWaitsOn(t *testing.T) {
	now := shellNow
	head := "2222222bbbb" + strings.Repeat("0", 29)
	build := func(gateAge time.Duration, created time.Duration) nowRow {
		in := nowIn(now)
		in.requests = []request{{Task: "feat", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder",
			Created: now.Add(-created), Commit: head}}
		if gateAge > 0 {
			in.agents["foureyes"].gates = map[string]string{msID(now.Add(-gateAge)): bus.FormatGateMeta("coder", "feat", "review feat at "+head[:8])}
		}
		return nowRowOf(t, nowOf(grouped(in)), "task:feat")
	}
	r := build(2*time.Hour, 3*time.Hour)
	if r.Section != nowInProgress || r.Phrase != "waits foureyes 2h" {
		t.Errorf("a fresh gate: section %v phrase %q", r.Section, r.Phrase)
	}
	r = build(30*time.Hour, 31*time.Hour)
	if r.Section != nowAttention || r.Phrase != "waits foureyes 1d" {
		t.Errorf("a gate held 30h: section %v phrase %q", r.Section, r.Phrase)
	}
	r = build(0, 129*time.Hour)
	if r.Section != nowAttention || r.State != nowUnclosed || !strings.HasPrefix(r.Phrase, "unclosed review") { // no ledger, no gate: nothing known of its verdicts
		t.Errorf("an old review with no gate: section %v phrase %q", r.Section, r.Phrase)
	}
	// approved at the head, no gate left: it waits on the merge
	in := nowIn(now)
	in.requests = []request{{Task: "feat", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder",
		Created: now.Add(-48 * time.Hour), Commit: head}}
	in.plan = planState{loaded: true, ledger: map[string][]bus.Verdict{"feat": {{Subject: "feat", Reviewer: "foureyes", Author: "coder", Decision: "approve", Head: head}}}, failed: map[string]bool{}}
	in.plan.in.VerdictsOK = true
	if r := nowRowOf(t, nowOf(grouped(in)), "task:feat"); r.Section != nowInProgress || r.Phrase != "approved by foureyes, waits merge" {
		t.Errorf("approved: section %v phrase %q", r.Section, r.Phrase)
	}
	// a reviewer who rejected, then approved at the same head: approved, no
	// changes asked (bus.Conclusive keeps both; foureyes' surviving M5)
	in.plan.ledger["feat"] = []bus.Verdict{
		{Subject: "feat", Reviewer: "foureyes", Author: "coder", Decision: "reject", Head: head},
		{Subject: "feat", Reviewer: "foureyes", Author: "coder", Decision: "approve", Head: head},
	}
	if r := nowRowOf(t, nowOf(grouped(in)), "task:feat"); r.Phrase != "approved by foureyes, waits merge" {
		t.Errorf("reject then approve: phrase %q", r.Phrase)
	}
	// the ledger read, no verdict at the head, no gate: nobody was asked
	in.plan.ledger["feat"] = nil
	if r := nowRowOf(t, nowOf(grouped(in)), "task:feat"); r.Section != nowAttention || r.State != nowUnclosed || !strings.HasPrefix(r.Phrase, "unclosed review") {
		t.Errorf("nobody asked: section %v phrase %q", r.Section, r.Phrase)
	}
}

// (5) a plan task waiting on another names its blocker, for Waiting's
// groups; its subject drops the title's lead-in that repeats the task's
// name ("cleaning-6-wake Cleaning up agents step 6: wake on demand").
func TestNowWaitingBlocker(t *testing.T) {
	in := nowIn(shellNow)
	row := func(id, title string, deps ...string) plan.Row {
		return plan.Row{Task: plan.Task{ID: id, Title: title, Owner: "coder"}, State: plan.Upcoming, WaitingOn: deps}
	}
	in.plan = boardPlan(
		row("cleaning-6-wake", "Cleaning up agents step 6: wake on demand, as far as the person's Q7 allows", "cleaning-5"),
		row("code-intel-3", "Code intelligence step 3: install and doctor", "code-intel-2"),
		row("notes", "spec: a note"),
	)
	m := nowOf(grouped(in))
	for _, c := range [][3]string{
		{"plan:cleaning-6-wake", "cleaning-6-wake wake on demand, as far as the person's Q7 allows", "cleaning-5"},
		{"plan:code-intel-3", "code-intel-3 install and doctor", "code-intel-2"},
		{"plan:notes", "notes spec: a note", ""}, // a lead-in that is not the task's name stays
	} {
		r := nowRowOf(t, m, c[0])
		if r.Subject != c[1] || r.Blocker != c[2] {
			t.Errorf("%s: subject %q blocker %q, want %q %q", c[0], r.Subject, r.Blocker, c[1], c[2])
		}
	}
}

// No id or SHA in a phrase built from free text.
func TestNowScrub(t *testing.T) {
	for in, want := range map[string]string{
		"no snapshot, escalating; 20 waiting, oldest 1796430070578-0": "no snapshot, escalating; 20 waiting",
		"approved by foureyes at 5dab9035":                            "approved by foureyes",
		"waits on 3e5300de027f8b71a15dc73b13eb8ddec6da9678 merge":     "waits on merge",
		"a decade of deadbeef":                                        "a decade of deadbeef",          // no digit: a word
		"blocked: needs 2000000 tokens":                               "blocked: needs 2000000 tokens", // no letter: a number (foureyes' nit)
		"acl-sync-3 accepted":                                         "acl-sync-3 accepted",
		// kanban-4 smoke: a balanced parenthetical keeps its close; only an
		// emptied or stray parenthesis goes
		"body lost (request 6m)":                 "body lost (request 6m)",
		"approved (at 5dab9035)":                 "approved",
		"review held (at 5dab9035) by foureyes":  "review held by foureyes",
		"(oldest 1796430070578-0) still waiting": "still waiting",
		"waits on (merge":                        "waits on merge",
	} {
		if got := nowScrub(in); got != want {
			t.Errorf("nowScrub(%q) = %q, want %q", in, got, want)
		}
	}
}

// A gate's ref is agentbus's genRef (base 36 of the challenger's UnixNano),
// not a stream id (the smoke on now-tab-readability: every real review read
// 0001-01-01 and went to Needs attention). Its age is its challenge entry's
// (Redis time) while the cmd stream holds it, else genRef's clock; an age
// that cannot be read is no alert.
func TestNowGateAge(t *testing.T) {
	now := shellNow
	head := "2222222bbbb" + strings.Repeat("0", 29)
	genRef := func(at time.Time) string { return strconv.FormatInt(at.UnixNano(), 36) }
	build := func(ref string, cmds ...bus.Event) nowRow {
		in := nowIn(now)
		in.requests = []request{{Task: "feat", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder",
			Created: now.Add(-48 * time.Hour), Commit: head}}
		in.agents["foureyes"].gates = map[string]string{ref: bus.FormatGateMeta("coder", "feat", "review feat at "+head[:8])}
		in.cmds = cmds
		return nowRowOf(t, nowOf(grouped(in)), "task:feat")
	}
	for _, c := range []struct {
		name   string
		row    nowRow
		sec    nowSection
		phrase string
	}{
		{"genRef 2h ago", build(genRef(now.Add(-2 * time.Hour))), nowInProgress, "waits foureyes 2h"},
		{"genRef 30h ago", build(genRef(now.Add(-30 * time.Hour))), nowAttention, "waits foureyes 1d"},
		{"its challenge entry, 3h ago, beats a skewed clock", build(genRef(now.Add(-40*time.Hour)),
			bus.Event{ID: msID(now.Add(-3 * time.Hour)), Kind: "cmd", Type: bus.CmdChallenge, From: "coder", Target: "foureyes", Ref: genRef(now.Add(-40 * time.Hour))}),
			nowInProgress, "waits foureyes 3h"},
		{"a ref with no time", build("review-of-feat"), nowInProgress, "waits foureyes"},
		{"a ref from the future", build(genRef(now.Add(48 * time.Hour))), nowInProgress, "waits foureyes"},
	} {
		if c.row.Section != c.sec || c.row.Phrase != c.phrase {
			t.Errorf("%s: section %v phrase %q, want %v %q", c.name, c.row.Section, c.row.Phrase, c.sec, c.phrase)
		}
	}
}
