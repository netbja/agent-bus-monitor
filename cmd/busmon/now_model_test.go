package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// busmon-three-tabs §4.1, §4.2, §4.3, §11 step 1: nowOf, the pure model of
// the Now tab. These tests read the model, never a screen.

const nowSelf = "charlie"

// nowIn is an input with nothing open: the agents known, the pilot running.
func nowIn(now time.Time) nowInput {
	running := func() *agentState {
		return &agentState{state: "working", lastSeen: now, stateAt: now.Add(-time.Hour), pane: "k/t1", registered: true,
			host: hostFacts{termsRead: true, live: true}, presence: presenceFacts{owesRead: true, rolesRead: true}}
	}
	agents := map[string]*agentState{"master": running(), "coder": running(), "coder2": running(), "foureyes": running()}
	return nowInput{workInput: workInput{pilot: "master", now: now, agents: agents}, self: nowSelf, noAccept: 30 * time.Minute, noReply: 2 * time.Hour}
}

// grouped fills the input's request groups from its board and cmds, as the
// shell does.
func grouped(in nowInput) nowInput {
	ri := reqInput{cmds: in.cmds, reqs: in.requests, self: in.self, now: in.now, gates: map[string]map[string]string{}}
	for n, a := range in.agents {
		if len(a.gates) > 0 {
			ri.gates[n] = a.gates
		}
	}
	if len(in.personGates) > 0 {
		ri.gates[in.self] = in.personGates
	}
	in.reqs = requestGroups(ri)
	return in
}

func nowRowOf(t *testing.T, m nowModel, key string) nowRow {
	t.Helper()
	for _, r := range m.Rows {
		if r.Key == key {
			return r
		}
	}
	var keys []string
	for _, r := range m.Rows {
		keys = append(keys, r.Key)
	}
	t.Fatalf("no row %s in %v", key, keys)
	return nowRow{}
}

func rowCount(m nowModel, key string) int {
	n := 0
	for _, r := range m.Rows {
		if r.Key == key {
			n++
		}
	}
	return n
}

func cmdAt(id, typ, from, target, ref, text string) bus.Event {
	return bus.Event{ID: id, Kind: "cmd", Type: typ, From: from, Target: target, Ref: ref, Message: text}
}

// §4.1: a task with a blocked state, an open request and a pending merge
// approval is one row, in its highest section (Needs you, its word the most
// urgent For you rank's), listing every
// record it joined; its ask, its plan row and its gate join it too.
func TestNowOneRowPerTask(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{{Task: "ship-it", Owner: "coder", State: "blocked", Tracked: true, From: "master", Target: "coder",
		Created: now.Add(-3 * time.Hour), BlockedReason: "waits for CI"}}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 7, Head: strings.Repeat("a", 40), Branch: "coder/ship-it", Subjects: []string{"ship-it"}, ApprovedAt: now.Add(-time.Hour).UnixMilli()}}}
	in.asks = []bus.Ask{{ID: "a1", From: "master", Title: "ship it now?", Task: "ship-it", State: "open", CreatedAt: now.Add(-time.Minute).UnixMilli(),
		Questions: []bus.AskQuestionState{{}}}}
	in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "t3", Title: "Ship it", Owner: "coder", Board: "ship-it"}, State: plan.Blocked}}}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-20 * time.Minute)): bus.FormatGateMeta("coder", "ship-it", "review ship-it at aaaaaaaa")}
	m := nowOf(grouped(in))
	if n := rowCount(m, "task:ship-it"); n != 1 {
		t.Fatalf("task:ship-it is %d rows", n)
	}
	r := nowRowOf(t, m, "task:ship-it")
	if r.Section != nowNeedsYou || r.State != "ask" { // For you's rank: the ask before the merge
		t.Errorf("section %v state %q, want Needs you, ask", r.Section, r.State)
	}
	kinds := map[string]bool{}
	for _, rec := range r.Records {
		kinds[rec.Kind] = true
	}
	for _, k := range []string{"request", "merge", "ask", "plan", "gate"} {
		if !kinds[k] {
			t.Errorf("the row lacks its %s record: %+v", k, r.Records)
		}
	}
	if !strings.HasPrefix(r.Subject, "t3 Ship it") || r.Owner != "coder" {
		t.Errorf("subject %q owner %q", r.Subject, r.Owner)
	}
	for _, k := range []string{"ask:a1", "merge:" + strings.Repeat("a", 40), "plan:t3"} {
		if rowCount(m, k) != 0 {
			t.Errorf("%s has its own row beside the task", k)
		}
	}
	// the word is the most urgent rank's, whatever joined first: a gate on
	// the person (joined after the merge) outranks the merge
	in.asks = nil
	ref := msID(now.Add(-2 * time.Minute))
	in.personGates = map[string]string{ref: bus.FormatGateMeta("coder", "ship-it", "review ship-it")}
	in.forYou = []attentionItem{{Rank: rankGate, Key: "gate:" + nowSelf + ":" + ref, Agent: nowSelf, By: "coder", At: now.Add(-2 * time.Minute)}}
	if r := nowRowOf(t, nowOf(grouped(in)), "task:ship-it"); r.State != "review" {
		t.Errorf("a merge and a gate on the person: %q, want review (For you's gate rank before merge)", r.State)
	}
}

// §4.2: one case per section rule, each on a row of its own; precedence is
// checked by adding a higher record to a lower row.
func TestNowSectionPrecedence(t *testing.T) {
	now := shellNow
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	tracked := func(task, state, target string, created time.Time) request {
		return request{Task: task, Owner: target, State: state, Tracked: true, From: "master", Target: target, Created: created, Updated: created}
	}
	cases := []struct {
		name  string
		build func(*nowInput)
		key   string
		sec   nowSection
		word  string
	}{
		{"an open ask to the person", func(in *nowInput) {
			in.asks = []bus.Ask{{ID: "a9", From: "master", Title: "go?", State: "open", Questions: []bus.AskQuestionState{{}}}}
		}, "ask:a9", nowNeedsYou, "ask"},
		{"a merge item, amber", func(in *nowInput) {
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: "b" + strings.Repeat("0", 39), Subjects: []string{"nowhere"}, Reasons: []string{"CI not read"}}}}
		}, "merge:b" + strings.Repeat("0", 39), nowNeedsYou, "merge"},
		{"a merge item, blocked", func(in *nowInput) {
			in.merge = bus.MergeQueueRecord{Blocked: []bus.MergeItem{{Head: "c" + strings.Repeat("0", 39), Subjects: []string{"nowhere"}, Approval: "stale"}}}
		}, "merge:c" + strings.Repeat("0", 39), nowNeedsYou, "merge"},
		{"the person's plan task, waiting", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "t1", Title: "Decide", Owner: plan.Person}, State: plan.Waiting}}}
		}, "plan:t1", nowNeedsYou, "decide"},
		{"the person's plan task, blocked", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "t2", Title: "Decide later", Owner: plan.Person}, State: plan.Blocked}}}
		}, "plan:t2", nowNeedsYou, "decide"},
		{"an untracked thread owed by the person", func(in *nowInput) {
			in.cmds = []bus.Event{cmdAt(msID(ago(time.Hour)), bus.CmdDirective, "master", nowSelf, "", "please sign the release")}
		}, "thr:" + msID(ago(time.Hour)), nowNeedsYou, "ask"},
		{"a For you wait item", func(in *nowInput) {
			in.forYou = []attentionItem{{Rank: rankWait, Key: "wait:coder:5", Agent: "coder", Text: "which base?", At: ago(time.Minute)}}
		}, "wait:coder:5", nowNeedsYou, "wait"},
		{"a For you gate item", func(in *nowInput) {
			ref := msID(ago(10 * time.Minute))
			in.personGates = map[string]string{ref: bus.FormatGateMeta("coder", "", "look at this")}
			in.forYou = []attentionItem{{Rank: rankGate, Key: "gate:" + nowSelf + ":" + ref, Agent: nowSelf, By: "coder", Text: "look at this", At: ago(10 * time.Minute)}}
		}, "thr:" + msID(ago(10*time.Minute)), nowNeedsYou, "review"},
		{"a tracked request blocked", func(in *nowInput) {
			in.requests = []request{tracked("blk", "blocked", "coder", ago(time.Hour))}
		}, "task:blk", nowAttention, "blocked"},
		{"a request closed unaccepted: done, in no section (foureyes on busmon-tabs-2a)", func(in *nowInput) {
			r := tracked("cu", "done", "coder", ago(20*24*time.Hour))
			r.ClosedUnaccepted = "body missing"
			in.requests = []request{r}
		}, "task:cu", nowDone, "done"},
		{"body lost", func(in *nowInput) {
			r := tracked("bl", "requested", "coder", ago(time.Minute))
			r.Availability = "missing"
			in.requests = []request{r}
		}, "task:bl", nowAttention, "body lost"},
		{"delivery missing", func(in *nowInput) {
			r := tracked("dm", "requested", "coder", ago(time.Minute))
			r.Delivery = "missing"
			in.requests = []request{r}
		}, "task:dm", nowAttention, "failed"},
		{"delivery expired", func(in *nowInput) {
			r := tracked("de", "requested", "coder", ago(time.Minute))
			r.Delivery = "expired"
			in.requests = []request{r}
		}, "task:de", nowAttention, "failed"},
		{"an escalation for the owner newer than its last status", func(in *nowInput) {
			in.requests = []request{tracked("esc", "accepted", "coder2", ago(3*time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
			in.cmds = []bus.Event{{ID: msID(ago(30 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "coder2", Message: "coder2 unread 40m"}}
		}, "task:esc", nowAttention, "failed"},
		{"owner lost", func(in *nowInput) {
			in.requests = []request{tracked("ol", "accepted", "coder", ago(time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
			in.agents["coder"] = goneAgent(bus.Owes{Tasks: []string{"ol (accepted)"}}, false)
		}, "task:ol", nowAttention, "stale"},
		{"no acceptance", func(in *nowInput) {
			in.requests = []request{tracked("na", "requested", "coder", ago(time.Hour))}
		}, "task:na", nowAttention, "stale"},
		{"no reply", func(in *nowInput) {
			in.requests = []request{tracked("nr", "accepted", "coder", ago(4*time.Hour))}
			in.requests[0].Accepted = ago(3 * time.Hour)
		}, "task:nr", nowAttention, "stale"},
		{"master down", func(in *nowInput) {
			delete(in.agents, "master")
		}, "master:down", nowAttention, "down"},
		{"a tracked request accepted", func(in *nowInput) {
			in.requests = []request{tracked("acc", "accepted", "coder", ago(time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
		}, "task:acc", nowInProgress, "accepted"},
		{"a tracked request in review", func(in *nowInput) {
			in.requests = []request{tracked("rev", "review", "coder", ago(time.Hour))}
			in.agents["foureyes"].gates = map[string]string{msID(ago(time.Minute)): bus.FormatGateMeta("coder", "rev", "review")}
		}, "task:rev", nowInProgress, "review"},
		{"a tracked request in review, no gate open: an unclosed review", func(in *nowInput) {
			in.requests = []request{tracked("unc", "review", "coder", ago(time.Hour))}
		}, "task:unc", nowAttention, nowUnclosed}, // busmon-agy-fixes-1, the person's directive
		{"a tracked request working", func(in *nowInput) {
			in.requests = []request{tracked("wk", "working", "coder", ago(time.Hour))}
		}, "task:wk", nowInProgress, "accepted"},
		{"an open review gate between agents", func(in *nowInput) {
			ref := msID(ago(5 * time.Minute))
			in.agents["foureyes"].gates = map[string]string{ref: bus.FormatGateMeta("coder2", "", "review my branch")}
			in.cmds = []bus.Event{cmdAt(ref, bus.CmdChallenge, "coder2", "foureyes", ref, "review my branch")}
		}, "thr:" + msID(ago(5*time.Minute)), nowInProgress, "review"},
		{"a plan task upcoming with an open dependency", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "t4", Title: "Later", Owner: "coder", After: []string{"t3"}}, State: plan.Upcoming, WaitingOn: []string{"t3"}}}}
		}, "plan:t4", nowWaiting, "waits"}, // the blocker is in its words and its group (now-tab-readability)
		{"a tracked request requested, no alert", func(in *nowInput) {
			in.requests = []request{tracked("q", "requested", "coder", ago(time.Minute))}
		}, "task:q", nowWaiting, "queued"},
		{"an untracked directive between agents", func(in *nowInput) {
			in.cmds = []bus.Event{cmdAt(msID(ago(time.Hour)), bus.CmdDirective, "master", "coder", "", "tidy the notes")}
		}, "thr:" + msID(ago(time.Hour)), nowOther, "directive"},
		{"a plan task upcoming and free", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{{Task: plan.Task{ID: "t5", Title: "Free", Owner: "coder"}, State: plan.Upcoming}}}
		}, "plan:t5", nowOther, "next"},
		{"a done request", func(in *nowInput) {
			in.requests = []request{tracked("fin", "done", "coder", ago(time.Hour))}
		}, "task:fin", nowDone, "done"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := nowIn(now)
			c.build(&in)
			r := nowRowOf(t, nowOf(grouped(in)), c.key)
			if r.Section != c.sec || r.State != c.word {
				t.Errorf("section %v state %q, want %v %q", r.Section, r.State, c.sec, c.word)
			}
		})
	}

	// a request closed unaccepted keeps the fact as its Done row's note
	in0 := nowIn(now)
	cu := tracked("cu", "done", "coder", ago(time.Hour))
	cu.ClosedUnaccepted = "body missing"
	in0.requests = []request{cu}
	if r := nowRowOf(t, nowOf(grouped(in0)), "task:cu"); r.Note != "closed, nothing delivered (body missing)" {
		t.Errorf("closed unaccepted: note %q", r.Note)
	}

	// precedence: the highest record wins, whatever came first
	in := nowIn(now)
	in.requests = []request{tracked("p", "requested", "coder", ago(time.Hour))} // Waiting? no: no acceptance → attention
	r := nowRowOf(t, nowOf(grouped(in)), "task:p")
	if r.Section != nowAttention {
		t.Fatalf("a stale request: %v", r.Section)
	}
	in.asks = []bus.Ask{{ID: "a2", From: "master", Title: "go?", Task: "p", State: "open", Questions: []bus.AskQuestionState{{}}}}
	if r = nowRowOf(t, nowOf(grouped(in)), "task:p"); r.Section != nowNeedsYou || r.State != "ask" {
		t.Fatalf("its ask: %v %q, want Needs you, ask", r.Section, r.State)
	}
}

// §4.2: only an untracked thread between agents is hidden (shown with the
// filter all); a tracked task between agents is shown, accepted in In
// progress and requested in Waiting; an untracked one with an escalation is
// not hidden.
func TestNowHidesOnlyUntrackedThreads(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{
		{Task: "inhand", Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour), Accepted: now.Add(-time.Minute)},
		{Task: "queued", Owner: "coder2", State: "requested", Tracked: true, From: "master", Target: "coder2", Created: now.Add(-time.Minute)},
	}
	dir := msID(now.Add(-2 * time.Hour))
	in.cmds = []bus.Event{cmdAt(dir, bus.CmdDirective, "master", "coder", "", "tidy the notes")}
	m := nowOf(grouped(in))
	if r := nowRowOf(t, m, "task:inhand"); r.Hidden || r.Section != nowInProgress {
		t.Errorf("tracked, accepted: hidden %v section %v", r.Hidden, r.Section)
	}
	if r := nowRowOf(t, m, "task:queued"); r.Hidden || r.Section != nowWaiting {
		t.Errorf("tracked, requested: hidden %v section %v", r.Hidden, r.Section)
	}
	if r := nowRowOf(t, m, "thr:"+dir); !r.Hidden || !r.Between {
		t.Errorf("untracked master→coder directive: hidden %v between %v", r.Hidden, r.Between)
	}
	// a directive to the person is never hidden
	in.cmds = append(in.cmds, cmdAt(msID(now.Add(-90*time.Minute)), bus.CmdDirective, "master", nowSelf, "", "sign it"))
	if r := nowRowOf(t, nowOf(grouped(in)), "thr:"+msID(now.Add(-90*time.Minute))); r.Hidden {
		t.Error("a directive to the person is hidden")
	}
	// an escalation older than its agent's last status is over: not joined
	in.cmds = append(in.cmds, bus.Event{ID: msID(now.Add(-2 * time.Hour)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "coder", Message: "coder unread"})
	if r := nowRowOf(t, nowOf(grouped(in)), "thr:"+dir); !r.Hidden || r.Section == nowAttention {
		t.Errorf("an old escalation: hidden %v section %v", r.Hidden, r.Section)
	}
	// an untracked thread with an escalation for its target is shown
	in.cmds = append(in.cmds, bus.Event{ID: msID(now.Add(-10 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "coder", Message: "coder unread"})
	if r := nowRowOf(t, nowOf(grouped(in)), "thr:"+dir); r.Hidden || r.Section != nowAttention {
		t.Errorf("with an escalation: hidden %v section %v", r.Hidden, r.Section)
	}
}

// §4.1: youCount, strip(), forYouLabel and triage's count (decideCount) read
// from nowModel equal workOf's on every work fixture.
func TestNowKeepsWorkCounters(t *testing.T) {
	fixtures := map[string]workInput{"mock-ups": workFixture(shellNow)}
	owed := workFixture(shellNow)
	owed.requests = append(owed.requests, request{Task: "sign-off", Tracked: true, State: "requested", From: "master", Target: nowSelf, Created: shellNow.Add(-time.Hour)})
	owed.reqs = requestGroups(reqInput{reqs: owed.requests, self: nowSelf, now: shellNow})
	fixtures["owed request"] = owed
	for _, st := range []plan.State{plan.Waiting, plan.Upcoming} {
		in := workFixture(shellNow)
		in.requests = append(in.requests, request{Task: "sign-off", Tracked: true, State: "requested", From: "master", Target: nowSelf})
		in.plan.rows = append(in.plan.rows, plan.Row{Task: plan.Task{ID: "t20", Title: "Decide: sign-off", Owner: plan.Person, Board: "sign-off"}, State: st})
		in.reqs = requestGroups(reqInput{reqs: in.requests, self: nowSelf, now: shellNow})
		fixtures["owed plan task "+string(st)] = in
	}
	noPlan := workFixture(shellNow)
	noPlan.plan = planState{}
	fixtures["no plan"] = noPlan
	fixtures["empty"] = workInput{now: shellNow}
	for name, w := range fixtures {
		work, now := workOf(w), nowOf(nowInput{workInput: w, self: nowSelf})
		if work.youCount() != now.youCount() || work.decideCount() != now.decideCount() {
			t.Errorf("%s: you %d/%d decide %d/%d", name, work.youCount(), now.youCount(), work.decideCount(), now.decideCount())
		}
		for _, unread := range []int{0, 3} {
			if work.strip(unread) != now.strip(unread) {
				t.Errorf("%s: strip(%d) %+v, now %+v", name, unread, work.strip(unread), now.strip(unread))
			}
		}
		if forYouLabel(work.strip(0)) != forYouLabel(now.strip(0)) {
			t.Errorf("%s: label %q, now %q", name, forYouLabel(work.strip(0)), forYouLabel(now.strip(0)))
		}
	}
}

// §4.3 r4b with the person's Q6 (1796336130489-0), the table of §11 step
// 1: a/n over the ledger when it is current, else over a merge item that is
// no blocked row. n counts the reviewers asked at the current head: a
// verdict at it, or a gate with a head token (a whole word of 7-40 lowercase
// hex) prefixing it. A gate is an old head's, and not counted, only when a
// token prefixes a head the subject is known to have had (a ledger verdict's
// head, the merge item's Head or ApprovedHead); any other makes it a/?.
func TestNowReviewCount(t *testing.T) {
	now := shellNow
	h1 := "1111111aaaa" + strings.Repeat("0", 29) // an old head
	h2 := "2222222bbbb" + strings.Repeat("0", 29) // the current head
	gate := func(text string) string { return bus.FormatGateMeta("coder", "feat", text) }
	ref := func(min int) string { return msID(now.Add(-time.Duration(min) * time.Minute)) }

	base := func() nowInput {
		in := nowIn(now)
		in.requests = []request{{Task: "feat", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder",
			Created: now.Add(-time.Hour), Commit: h2}}
		return in
	}
	withLedger := func(in nowInput, vs ...bus.Verdict) nowInput {
		in.plan = planState{loaded: true, ledger: map[string][]bus.Verdict{"feat": vs}, failed: map[string]bool{}}
		in.plan.in.VerdictsOK = true
		return in
	}
	approve := func(who, head string) bus.Verdict {
		return bus.Verdict{Subject: "feat", Reviewer: who, Author: "coder", Decision: "approve", Head: head}
	}
	// the count, as the row's state shows it; a row with a merge item is
	// Needs you (merge), its count kept on Review for the drawer
	count := func(in nowInput) (string, nowRow) {
		r := nowRowOf(t, nowOf(grouped(in)), "task:feat")
		want := r.Review.word()
		if want == "review" && len(r.Review.Waits) == 0 { // no gate, no count: an unclosed review (busmon-agy-fixes-1)
			want = nowUnclosed
		}
		if len(in.merge.Items)+len(in.merge.Blocked) == 0 && r.State != want {
			t.Errorf("state %q, want %q (review %q)", r.State, want, r.Review.word())
		}
		return r.Review.word(), r
	}
	branches := map[string]func(gates map[string]string) nowInput{
		// h1 is known: reviewer-codex's verdict names it
		"ledger": func(gates map[string]string) nowInput {
			in := base()
			in.agents["foureyes"].gates = gates
			return withLedger(in, approve("security", h2), approve("reviewer-codex", h1))
		},
		// h1 is known: the merge item's ApprovedHead
		"no ledger, merge item": func(gates map[string]string) nowInput {
			in := base()
			in.agents["foureyes"].gates = gates
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: h2, ApprovedHead: h1, Subjects: []string{"feat"}, Approvers: []string{"security"}}}}
			return in
		},
	}
	cases := []struct {
		name  string
		gates map[string]string
		want  string
	}{
		{"an old head's gate beside the current head's", map[string]string{ref(30): gate("review feat at " + h1[:8]), ref(5): gate("review feat at " + h2[:8])}, "review 1/2"},
		{"a gate naming no head", map[string]string{ref(5): gate("please review feat")}, "review 1/?"},
		{"the 8-character prefix", map[string]string{ref(5): gate("review feat at " + h2[:8])}, "review 1/2"},
		{"the 40 characters", map[string]string{ref(5): gate("review feat at " + h2)}, "review 1/2"},
		{"the 7-character prefix", map[string]string{ref(5): gate("review feat at " + h2[:7] + " please")}, "review 1/2"},
		{"only a 6-character hex word", map[string]string{ref(5): gate("review feat at " + h2[:6] + " please")}, "review 1/?"},
		{"both H1 and H2", map[string]string{ref(5): gate("review feat at " + h2[:8] + ", supersedes " + h1[:8])}, "review 1/2"},
		{"a bus id and a date", map[string]string{ref(5): gate("review feat, see 1796328686481-0 of 20261203")}, "review 1/?"},
		{"a hex-looking word that is no head", map[string]string{ref(5): gate("from origin/dev d5bc8f82 (deadbeef), decade")}, "review 1/?"},
		{"a prefix glued to a word", map[string]string{ref(5): gate("review feat at x" + h2[:12])}, "review 1/?"},
		{"H1, a known old head, alone", map[string]string{ref(5): gate("review feat at " + h1[:8])}, "review 1/1"},
	}
	for name, build := range branches {
		for _, c := range cases {
			got, r := count(build(c.gates))
			if got != c.want {
				t.Errorf("%s, %s: %q, want %q (review %+v)", name, c.name, got, c.want, r.Review)
			}
			if c.want == "review 1/?" && len(r.Review.Unplaced) != 1 {
				t.Errorf("%s, %s: the drawer's head not named %v, want the gate", name, c.name, r.Review.Unplaced)
			}
		}
	}
	// no ledger, the merge item names no H1: a gate at H1 cannot be placed
	in := base()
	in.agents["foureyes"].gates = map[string]string{ref(5): gate("review feat at " + h1[:8])}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: h2, Subjects: []string{"feat"}, Approvers: []string{"security"}}}}
	if got, _ := count(in); got != "review 1/?" {
		t.Errorf("no ledger, H1 unknown: %q, want review 1/?", got)
	}

	// no count, review alone: no plan, only a blocked merge row
	in = base()
	in.merge = bus.MergeQueueRecord{Blocked: []bus.MergeItem{{Head: h2, Subjects: []string{"feat"}, Approvers: []string{"security"}, Approval: "stale"}}}
	in.agents["foureyes"].gates = map[string]string{ref(5): gate("review at " + h2)}
	if got, r := count(in); got != "review" || r.Review == nil || !r.Review.NoLedger {
		t.Errorf("blocked merge row, no plan: %q %+v, want review alone", got, r.Review)
	}
	// no count: the ledger mid catch-up, no merge item
	in = withLedger(base(), approve("security", h2))
	in.plan.in.VerdictsOK = false
	in.agents["foureyes"].gates = map[string]string{ref(5): gate("review at " + h2)}
	if got, r := count(in); got != "review" || r.Review == nil || !r.Review.NoLedger {
		t.Errorf("ledger mid catch-up: %q %+v, want review alone", got, r.Review)
	}
	// a failed ledger read is not current either
	in = withLedger(base(), approve("security", h2))
	in.plan.failed["verdicts"] = true
	if got, _ := count(in); got != "review" {
		t.Errorf("ledger read failed: %q, want review alone", got)
	}
	// no challenge yet: review alone
	if got, _ := count(withLedger(base())); got != "review" {
		t.Errorf("no verdict, no gate: %q, want review", got)
	}
	// a reject at the head is asked, not approving
	if got, _ := count(withLedger(base(), approve("security", h2), bus.Verdict{Subject: "feat", Reviewer: "foureyes", Author: "coder", Decision: "reject", Head: h2})); got != "review 1/2" {
		t.Errorf("an approve and a reject at the head: %q, want review 1/2", got)
	}
}

// §4.3, the person's Q6: the prefix match is for display only. A gate
// naming H2 by its 8-character prefix is in n; an approve whose head holds
// only that prefix is not in CurrentApprovers, so not in a; the person's
// merge yes with the prefix is refused. And nothing but the model reads the
// counter: no other non-test file of busmon names its fields.
func TestReviewCountIsDisplayOnly(t *testing.T) {
	now := shellNow
	h2 := "2222222bbbb" + strings.Repeat("0", 29)
	in := nowIn(now)
	in.requests = []request{{Task: "feat", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-time.Hour), Commit: h2}}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-time.Minute)): bus.FormatGateMeta("coder", "feat", "review feat at "+h2[:8])}
	prefixed := bus.Verdict{Subject: "feat", Reviewer: "security", Author: "coder", Decision: "approve", Head: h2[:8]}
	in.plan = planState{loaded: true, ledger: map[string][]bus.Verdict{"feat": {prefixed}}, failed: map[string]bool{}}
	in.plan.in.VerdictsOK = true
	rv := nowRowOf(t, nowOf(grouped(in)), "task:feat").Review
	if !slices.Contains(rv.Asked, "foureyes") || slices.Contains(rv.Approvers, "security") {
		t.Fatalf("asked %v approvers %v: the prefixed gate is in n, the prefixed approve not in a", rv.Asked, rv.Approvers)
	}
	if a := bus.CurrentApprovers([]bus.Verdict{prefixed}, h2); len(a) != 0 {
		t.Fatalf("CurrentApprovers took a prefix: %v", a)
	}
	if _, _, err := (*bus.Bus)(nil).TypedMergeApproval(context.Background(), nowSelf, 1, h2[:8]); err == nil || !strings.Contains(err.Error(), "must be a full commit SHA") {
		t.Fatalf("a merge yes on a prefix: %v", err)
	}
	reads := regexp.MustCompile(`\bnowReview\b|\.Review\.(Approvers|Asked|Unplaced|Head|NoLedger|word)\b|\bheadWord\b`)
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("glob: %v %v", files, err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "now_model.go" {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := reads.FindIndex(b); loc != nil {
			t.Errorf("%s reads the review counter (%q): it is for display only (busmon-three-tabs §4.3, Q6)", f, b[loc[0]:loc[1]])
		}
	}
}

// §8.4: Now reads nothing new: the poll's reader interface keeps its methods.
// busReaderMethods is busReader's method count on origin/dev at step 1.
const busReaderMethods = 24

func TestNowNoNewReads(t *testing.T) {
	if n := reflect.TypeOf((*busReader)(nil)).Elem().NumMethod(); n != busReaderMethods {
		t.Fatalf("busReader has %d methods, was %d: Now must not add a read (busmon-three-tabs §8.4)", n, busReaderMethods)
	}
}

// §4.2, the order inside a section: Needs you by For you's rank then age;
// Needs attention the oldest alert first; In progress and Waiting by
// priority then oldest first; Other open in plan file order.
func TestNowSectionOrder(t *testing.T) {
	now := shellNow
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	in := nowIn(now)
	in.asks = []bus.Ask{{ID: "a1", From: "master", Title: "go?", State: "open", CreatedAt: ago(time.Minute).UnixMilli(), Questions: []bus.AskQuestionState{{}}}}
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: "m1", Subjects: []string{"x"}, ApprovedAt: ago(5 * time.Hour).UnixMilli()}}}
	acc := func(task, prio string, created time.Duration) request {
		return request{Task: task, Owner: "coder", State: "accepted", Tracked: true, From: "master", Target: "coder", Priority: prio,
			Created: ago(created), Accepted: ago(time.Minute)}
	}
	in.requests = []request{
		acc("old", "", 50*time.Minute), acc("new", "", 10*time.Minute), acc("urgent", "high", 5*time.Minute), acc("later", "low", 90*time.Minute),
		{Task: "stale1", Owner: "coder", State: "requested", Tracked: true, From: "master", Target: "coder", Created: ago(time.Hour)},
		{Task: "stale2", Owner: "coder", State: "requested", Tracked: true, From: "master", Target: "coder", Created: ago(3 * time.Hour)},
	}
	in.plan = planState{loaded: true, rows: []plan.Row{
		{Task: plan.Task{ID: "p2", Title: "second", Owner: "coder"}, State: plan.Upcoming},
		{Task: plan.Task{ID: "p1", Title: "first", Owner: "coder"}, State: plan.Upcoming},
	}}
	var got []string
	for _, r := range nowOf(grouped(in)).Rows {
		got = append(got, r.Key)
	}
	want := []string{"ask:a1", "merge:m1", "task:stale2", "task:stale1", "task:urgent", "task:old", "task:new", "task:later", "plan:p2", "plan:p1"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
}

// busmon-agy-p1 item 4 (the person, option A): an untracked directive's row
// reads a short headline, its first clause in at most nowHeadlineW cells; the
// whole prose stays in the drawer and on the page.
func TestNowDirectiveHeadline(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	long := "From origin/dev, after your current reviews: security, foureyes and reviewer-codex declare their state with agentbus status all day"
	for _, c := range []struct{ text, want string }{
		{"tidy the notes", "tidy the notes"},
		{long, "From origin/dev, after your current reviews"},
		{"Memory 90% of your share: run go test only under agentbus run --cap", "Memory 90% of your share"},
		{"ui-agy-role: #1069 merged; please run agentbus request done", "ui-agy-role"},
		{"/tmp quota is full. remove your stale copies now", "/tmp quota is full"},
		{"The person's typed request: pop an agy agent", "The person's typed request"},
		// no clause break in the first 45 cells: cut at a word, an ellipsis
		{"please make the refusal name the working prefix example and propose verifying a default prefix", "please make the refusal name the working" + GlyphEllipsis},
		// foureyes r1: the dash ends, the trailing punctuation, the empty fallback
		{"Rebase on dev — then ask foureyes", "Rebase on dev"},
		{"Rebase on dev - then ask foureyes", "Rebase on dev"},
		{"Merge lot 1 now.", "Merge lot 1 now"},
		{"... then go", "... then go"},
		// reviewer-codex r2: an abbreviation's period ends no clause
		{"e.g. update the quota defaults", "e.g. update the quota defaults"},
		{"Fix the gauges, i.e. the ctx bars. Then rerun", "Fix the gauges, i.e. the ctx bars"},
		{"Ask foureyes (E.g. on width). Then go", "Ask foureyes (E.g. on width)"},
		{"Keep the logs etc: drop the rest", "Keep the logs etc"}, // only a period is an abbreviation's
	} {
		in := nowIn(now)
		id := msID(ago(time.Hour))
		in.cmds = []bus.Event{cmdAt(id, bus.CmdDirective, "master", "coder", "", c.text)}
		r := nowRowOf(t, nowOf(grouped(in)), "thr:"+id)
		if r.Subject != c.want || Width(r.Subject) > nowHeadlineW {
			t.Errorf("%q: subject %q, want %q (at most %d cells)", c.text, r.Subject, c.want, nowHeadlineW)
		}
	}
	// a notice (no wake) is not a directive: its subject stays whole
	in := nowIn(now)
	id := msID(ago(time.Hour))
	e := cmdAt(id, bus.CmdDirective, "master", "coder", "", long)
	e.NoWake = true
	in.cmds = []bus.Event{e}
	if r := nowRowOf(t, nowOf(grouped(in)), "thr:"+id); r.Subject != long {
		t.Errorf("a notice: subject %q, want it whole", r.Subject)
	}
}
