package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// busmon-kanban §3 (step 3): the Board's model over nowOf.

func boardFor(in nowInput, all bool) boardModel {
	in = grouped(in)
	return boardOf(nowOf(in), in, all)
}

// where is the place of row key on b: a column's name, "queued", "other",
// or "off"; and its card.
func where(b boardModel, key string) (string, boardCard) {
	var found []string
	var card boardCard
	for c := range b.Cols {
		for _, it := range b.Cols[c] {
			for _, cd := range it.Cards {
				if cd.Row.Key == key {
					found, card = append(found, boardCol(c).String()), cd
				}
			}
		}
	}
	for _, cd := range b.Queued {
		if cd.Row.Key == key {
			found, card = append(found, "queued"), cd
		}
	}
	for _, cd := range b.Other {
		if cd.Row.Key == key {
			found, card = append(found, "other"), cd
		}
	}
	switch len(found) {
	case 0:
		return "off", card
	case 1:
		return found[0], card
	}
	return "twice: " + strings.Join(found, ", "), card
}

func tracked(task, state, target string, created time.Time) request {
	return request{Task: task, Owner: target, State: state, Tracked: true, From: "master", Target: target, Created: created, Updated: created}
}

func planRow(id, owner string, st plan.State) plan.Row {
	return plan.Row{Task: plan.Task{ID: id, Title: "t " + id, Owner: owner}, State: st}
}

type boardCase struct {
	name  string
	build func(*nowInput)
	key   string
	want  string // a column's name, queued, other or off
	mark  string // a mark's word the card carries, "" none
	owner string // the card's owner, "" not checked
}

// boardCases is one fixture per rule of §3.2's tables, the precedence and
// the plan states.
func boardCases() []boardCase {
	now := shellNow
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	head := func(c string) string { return c + strings.Repeat("0", 39) }
	gateOn := func(in *nowInput, task string) {
		in.agents["foureyes"].gates = map[string]string{msID(ago(time.Minute)): bus.FormatGateMeta("coder", task, "review")}
	}
	return []boardCase{
		// For you: an item with no stage is no card, master's chat holds it (board-redesign §3.1, §4.1)
		{"an open ask", func(in *nowInput) {
			in.asks = []bus.Ask{{ID: "a9", From: "master", Title: "go?", State: "open", Questions: []bus.AskQuestionState{{}}}}
		}, "ask:a9", "off", "", ""},
		{"a request to the person still requested", func(in *nowInput) {
			in.requests = []request{tracked("tp", "requested", nowSelf, ago(time.Minute))}
		}, "task:tp", "In progress", "", ""},
		{"a gate holding the person", func(in *nowInput) {
			ref := msID(ago(10 * time.Minute))
			in.personGates = map[string]string{ref: bus.FormatGateMeta("coder", "", "look at this")}
			in.forYou = []attentionItem{{Rank: rankGate, Key: "gate:" + nowSelf + ":" + ref, Agent: nowSelf, By: "coder", Text: "look at this", At: ago(10 * time.Minute)}}
		}, "thr:" + msID(ago(10*time.Minute)), "off", "", ""},
		{"a wait on the person", func(in *nowInput) {
			in.forYou = []attentionItem{{Rank: rankWait, Key: "wait:coder:5", Agent: "coder", Text: "which base?", At: ago(time.Minute)}}
		}, "wait:coder:5", "off", "", ""},
		{"a report --needs", func(in *nowInput) {
			in.forYou = []attentionItem{{Rank: rankReport, Key: "report:r1", Agent: "coder", Text: "look", At: ago(time.Minute)}}
		}, "report:r1", "off", "", ""},
		{"a thread owed", func(in *nowInput) {
			in.cmds = []bus.Event{cmdAt(msID(ago(time.Hour)), bus.CmdDirective, "master", nowSelf, "", "please sign the release")}
		}, "thr:" + msID(ago(time.Hour)), "off", "", ""},
		{"a plan decision (the person's task waiting, no ask)", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t1", plan.Person, plan.Waiting)}}
		}, "plan:t1", "off", "", ""},
		{"the person's plan task blocked, no ask", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t2", plan.Person, plan.Blocked)}}
		}, "plan:t2", "off", "", ""},
		{"the plan draft", func(in *nowInput) {
			in.asks = []bus.Ask{{ID: "ad", From: "master", Title: "draft", State: "open", Questions: []bus.AskQuestionState{{}}}}
			in.draft = &bus.PlanDraft{Plan: "v9", Ask: "ad"}
		}, "plan-draft:v9", "off", "", ""},
		{"the promotion", func(in *nowInput) {
			in.asks = []bus.Ask{{ID: "ap", From: "master", Title: "promote", State: "open", Questions: []bus.AskQuestionState{{}}}}
			in.promote = &bus.PromoteRecord{Sha: head("d"), Ask: "ap"}
		}, nowPromoteKey + head("d"), "off", "", ""},
		{"the delivery base offer", func(in *nowInput) { in.baseOffer = "set dev" }, nowBaseKey, "off", "", ""},
		{"a merge the person's m may do", func(in *nowInput) {
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("e"), Subjects: []string{"nowhere"}, Mergeable: true}}}
		}, "merge:" + head("e"), "Review", "", ""},
		// Blocked
		{"a request blocked", func(in *nowInput) {
			in.requests = []request{tracked("blk", "blocked", "coder", ago(time.Hour))}
		}, "task:blk", "Blocked", "", ""},
		{"delivery missing", func(in *nowInput) {
			r := tracked("dm", "requested", "coder", ago(time.Minute))
			r.Delivery = "missing"
			in.requests = []request{r}
		}, "task:dm", "Blocked", "", ""},
		{"delivery expired", func(in *nowInput) {
			r := tracked("de", "requested", "coder", ago(time.Minute))
			r.Delivery = "expired"
			in.requests = []request{r}
		}, "task:de", "Blocked", "", ""},
		{"an escalation joined to the owner's task", func(in *nowInput) {
			in.requests = []request{tracked("esc", "accepted", "coder2", ago(3*time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
			in.cmds = []bus.Event{{ID: msID(ago(30 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "coder2", Message: "coder2 unread 40m"}}
		}, "task:esc", "Blocked", "", ""},
		{"another's plan task blocked (a mission's, no board record)", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t6", "coder", plan.Blocked)}}
		}, "plan:t6", "Blocked", "", ""},
		{"an untracked entry blocked", func(in *nowInput) {
			in.requests = []request{{Task: "ub", Owner: "coder", State: "blocked", Updated: ago(time.Minute)}}
		}, "task:ub", "Blocked", "", ""},
		// Merge
		{"a merge item, amber", func(in *nowInput) {
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("b"), Subjects: []string{"nowhere"}, Reasons: []string{"CI not read"}}}}
		}, "merge:" + head("b"), "Review", "", ""},
		{"a merge item, blocked", func(in *nowInput) {
			in.merge = bus.MergeQueueRecord{Blocked: []bus.MergeItem{{Head: head("c"), Subjects: []string{"nowhere"}, Approval: "stale"}}}
		}, "merge:" + head("c"), "Review", "", ""},
		{"a request whose approved head is not delivered yet", func(in *nowInput) {
			in.requests = []request{tracked("und", "review", "coder", ago(time.Hour))}
			gateOn(in, "und")
			in.merge = bus.MergeQueueRecord{Undelivered: []bus.MergeUndelivered{{Subject: "und", Branch: "coder/und"}}}
		}, "task:und", "Review", "", ""},
		// Review
		{"a request in review", func(in *nowInput) {
			in.requests = []request{tracked("rev", "review", "coder", ago(time.Hour))}
			gateOn(in, "rev")
		}, "task:rev", "Review", "", ""},
		{"an unclosed review stays in Review, marked", func(in *nowInput) {
			in.requests = []request{tracked("unc", "review", "coder", ago(time.Hour))}
		}, "task:unc", "Review", nowUnclosed, ""},
		{"a gate between agents", func(in *nowInput) {
			ref := msID(ago(5 * time.Minute))
			in.agents["foureyes"].gates = map[string]string{ref: bus.FormatGateMeta("coder2", "", "review my branch")}
			in.cmds = []bus.Event{cmdAt(ref, bus.CmdChallenge, "coder2", "foureyes", ref, "review my branch")}
		}, "thr:" + msID(ago(5*time.Minute)), "off", "", ""}, // between agents: shown with filter all (TestBoardFilterAll)
		{"a plan task in review", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t7", "coder", plan.InReview)}}
		}, "plan:t7", "Review", "", ""},
		// In progress
		{"a request accepted", func(in *nowInput) {
			in.requests = []request{tracked("acc", "accepted", "coder", ago(time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
		}, "task:acc", "In progress", "", ""},
		{"a request working", func(in *nowInput) {
			in.requests = []request{tracked("wk", "working", "coder", ago(time.Hour))}
		}, "task:wk", "In progress", "", ""},
		{"a plan task in progress", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t8", "coder", plan.InProgress)}}
		}, "plan:t8", "In progress", "", ""},
		{"a plan answer master is to record", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t9", plan.Person, plan.Answered)}}
		}, "plan:t9", "In progress", "", "master"},
		{"another's plan task waiting for the person, no ask", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t10", "coder", plan.Waiting)}}
		}, "plan:t10", "In progress", "waiting", ""},
		{"another's plan task waiting with an ask: in progress, no mark", func(in *nowInput) {
			r := planRow("t13", "coder", plan.Waiting)
			r.Ask = "a13"
			in.plan = planState{loaded: true, rows: []plan.Row{r}}
			in.asks = []bus.Ask{{ID: "a13", From: "coder", Title: "which?", State: "open", Questions: []bus.AskQuestionState{{}}}}
		}, "plan:t13", "In progress", "", ""},
		{"an untracked entry working", func(in *nowInput) {
			in.requests = []request{{Task: "uw", Owner: "coder", State: "working", Updated: ago(time.Minute)}}
		}, "task:uw", "In progress", "", ""},
		{"an untracked entry idle", func(in *nowInput) {
			in.requests = []request{{Task: "ui", Owner: "coder", State: "idle", Updated: ago(time.Minute)}}
		}, "task:ui", "In progress", "", ""},
		{"an untracked entry waiting", func(in *nowInput) {
			in.requests = []request{{Task: "uwt", Owner: "coder", State: "waiting", Updated: ago(time.Minute)}}
		}, "task:uwt", "In progress", "", ""},
		{"a queued request with a mark is a card", func(in *nowInput) {
			in.requests = []request{tracked("na", "requested", "coder", ago(time.Hour))} // not accepted after noAccept
		}, "task:na", "In progress", "stale", ""},
		// the folds
		{"a request requested", func(in *nowInput) {
			in.requests = []request{tracked("q", "requested", "coder", ago(time.Minute))}
		}, "task:q", "queued", "", ""},
		{"a plan task upcoming with a blocker", func(in *nowInput) {
			r := planRow("t4", "coder", plan.Upcoming)
			r.WaitingOn = []string{"t3"}
			in.plan = planState{loaded: true, rows: []plan.Row{r}}
		}, "plan:t4", "queued", "", ""},
		// Done and off the board
		{"a done request", func(in *nowInput) {
			in.requests = []request{tracked("fin", "done", "coder", ago(time.Hour))}
		}, "task:fin", "Done", "", ""},
		{"a done plan task", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t11", "coder", plan.Done)}}
		}, "plan:t11", "Done", "", ""},
		{"an untracked entry done", func(in *nowInput) {
			in.requests = []request{{Task: "ud", Owner: "coder", State: "done", Updated: ago(time.Minute)}}
		}, "task:ud", "Done", "", ""},
		{"a plan task upcoming and free", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t5", "coder", plan.Upcoming)}}
		}, "plan:t5", "off", "", ""},
		{"a plan task never read", func(in *nowInput) {
			in.plan = planState{loaded: true, rows: []plan.Row{planRow("t12", "coder", plan.Unknown)}}
		}, "plan:t12", "off", "", ""},
		{"master down: the alert line's", func(in *nowInput) { delete(in.agents, "master") }, "master:down", "off", "", ""},
		{"an escalation joined to nothing: the alert line's", func(in *nowInput) {
			in.cmds = []bus.Event{{ID: msID(ago(30 * time.Minute)), Kind: "cmd", Type: bus.CmdEscalation, From: "dispatch", Target: "master", Agent: "coder2", Message: "coder2 unread 40m"}}
			in.agents["coder2"].stateAt = ago(time.Hour)
		}, "esc:" + msID(ago(30*time.Minute)), "off", "", ""},
		// precedence (§10 step 3)
		{"an ask and a blocked request: Blocked, the ask its item", func(in *nowInput) {
			in.requests = []request{tracked("p1", "blocked", "coder", ago(time.Hour))}
			in.asks = []bus.Ask{{ID: "a2", From: "master", Title: "go?", Task: "p1", State: "open", Questions: []bus.AskQuestionState{{}}}}
		}, "task:p1", "Blocked", "", ""},
		{"blocked and an amber merge: Blocked", func(in *nowInput) {
			in.requests = []request{tracked("p2", "blocked", "coder", ago(time.Hour))}
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("f"), Subjects: []string{"p2"}, Reasons: []string{"CI not read"}}}}
		}, "task:p2", "Blocked", "", ""},
		{"an amber merge and a review: Review (Merge's)", func(in *nowInput) {
			in.requests = []request{tracked("p3", "review", "coder", ago(time.Hour))}
			gateOn(in, "p3")
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("a"), Subjects: []string{"p3"}, Reasons: []string{"CI not read"}}}}
		}, "task:p3", "Review", "", ""},
		{"a ready merge and a review: Review, the merge its item", func(in *nowInput) {
			in.requests = []request{tracked("p4", "review", "coder", ago(time.Hour))}
			gateOn(in, "p4")
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("9"), Subjects: []string{"p4"}, Mergeable: true}}}
		}, "task:p4", "Review", "", ""},
		{"a stale accepted task stays In progress, marked", func(in *nowInput) {
			in.requests = []request{tracked("nr", "accepted", "coder", ago(4*time.Hour))}
			in.requests[0].Accepted = ago(3 * time.Hour)
		}, "task:nr", "In progress", "stale", ""},
		{"body lost leaves the column, marked", func(in *nowInput) {
			r := tracked("bl", "accepted", "coder", ago(time.Minute))
			r.Availability = "missing"
			in.requests = []request{r}
		}, "task:bl", "In progress", "body lost", ""},
		{"a review held past 24 h stays in Review, marked", func(in *nowInput) {
			in.requests = []request{tracked("late", "review", "coder", ago(30*time.Hour))}
			in.requests[0].Commit = head("2")
			in.agents["foureyes"].gates = map[string]string{msID(ago(26 * time.Hour)): bus.FormatGateMeta("coder", "late", "review late at "+head("2")[:8])}
		}, "task:late", "Review", "review", ""},
	}
}

func TestBoardPlacement(t *testing.T) {
	for _, c := range boardCases() {
		t.Run(c.name, func(t *testing.T) {
			in := nowIn(shellNow)
			c.build(&in)
			b := boardFor(in, false)
			got, card := where(b, c.key)
			if got != c.want {
				t.Fatalf("%s: %s, want %s", c.key, got, c.want)
			}
			var marks []string
			for _, m := range card.Marks {
				marks = append(marks, m.Word)
			}
			if c.mark == "" && len(marks) > 0 || c.mark != "" && !strings.Contains(strings.Join(marks, ","), c.mark) {
				t.Errorf("marks %v, want %q", marks, c.mark)
			}
			if c.owner != "" && card.Owner != c.owner {
				t.Errorf("owner %q, want %q", card.Owner, c.owner)
			}
			if len(b.Unplaced) > 0 {
				t.Errorf("records no rule places: %v", b.Unplaced)
			}
		})
	}
}

// Every case at once: every rule still holds beside the others, no row key
// is in two places, and no record is left unplaced.
func TestBoardAllAtOnce(t *testing.T) {
	in := nowIn(shellNow)
	var keys []string
	for _, c := range boardCases() {
		next := nowIn(shellNow)
		c.build(&next)
		in.asks = append(in.asks, next.asks...)
		in.requests = append(in.requests, next.requests...)
		in.cmds = append(in.cmds, next.cmds...)
		in.forYou = append(in.forYou, next.forYou...)
		in.merge.Items = append(in.merge.Items, next.merge.Items...)
		in.merge.Blocked = append(in.merge.Blocked, next.merge.Blocked...)
		in.merge.Undelivered = append(in.merge.Undelivered, next.merge.Undelivered...)
		if next.plan.loaded {
			in.plan.loaded = true
			in.plan.rows = append(in.plan.rows, next.plan.rows...)
		}
		for ref, meta := range next.personGates {
			if in.personGates == nil {
				in.personGates = map[string]string{}
			}
			in.personGates[ref] = meta
		}
		for n, a := range next.agents {
			for ref, meta := range a.gates {
				if in.agents[n].gates == nil {
					in.agents[n].gates = map[string]string{}
				}
				in.agents[n].gates[ref] = meta
			}
		}
		keys = append(keys, c.key)
	}
	b := boardFor(in, true)
	for _, k := range keys {
		if got, _ := where(b, k); strings.HasPrefix(got, "twice") {
			t.Errorf("%s: %s", k, got)
		}
	}
	if len(b.Unplaced) > 0 {
		t.Errorf("records no rule places: %v", b.Unplaced)
	}
}

// A record kind no rule places is reported (a kind added later must be
// placed by its PR), and its row is still shown.
func TestBoardUnplacedKind(t *testing.T) {
	var b boardModel
	r := nowRow{Key: "x:1", Records: []nowRecord{{Kind: "newkind", Word: "w", Section: nowInProgress}}}
	card, p := b.place(r, nowInput{})
	if p != placeOther || len(b.Unplaced) != 1 || b.Unplaced[0] != "newkind/w" || card.Row.Key != "x:1" {
		t.Fatalf("place %v unplaced %v", p, b.Unplaced)
	}
}

// §3.2 filter all: a thread between agents shows in the column its records
// give; with no stage, in the other open fold. Without it, neither.
func TestBoardFilterAll(t *testing.T) {
	in := nowIn(shellNow)
	ref := msID(shellNow.Add(-time.Hour))
	in.cmds = []bus.Event{cmdAt(ref, bus.CmdDirective, "master", "coder", "", "tidy the notes")}
	if got, _ := where(boardFor(in, false), "thr:"+ref); got != "off" {
		t.Errorf("without all: %s", got)
	}
	if got, _ := where(boardFor(in, true), "thr:"+ref); got != "other" {
		t.Errorf("with all: %s", got)
	}
	// a gate between agents: in Review, with all
	in = nowIn(shellNow)
	ref = msID(shellNow.Add(-5 * time.Minute))
	in.agents["foureyes"].gates = map[string]string{ref: bus.FormatGateMeta("coder2", "", "review my branch")}
	in.cmds = []bus.Event{cmdAt(ref, bus.CmdChallenge, "coder2", "foureyes", ref, "review my branch")}
	if got, _ := where(boardFor(in, false), "thr:"+ref); got != "off" {
		t.Errorf("a gate between agents without all: %s", got)
	}
	if got, _ := where(boardFor(in, true), "thr:"+ref); got != "Review" {
		t.Errorf("a gate between agents with all: %s", got)
	}
}

// §3.3: two cards of one owner and cause fold into one group card; one does
// not; For you's count counts a group's members.
func TestBoardGroups(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("u1", "review", "coder", shellNow.Add(-time.Hour)), tracked("u2", "review", "coder", shellNow.Add(-2*time.Hour)),
		tracked("u3", "review", "coder2", shellNow.Add(-time.Hour))}
	b := boardFor(in, false)
	col := b.Cols[boardReview]
	if len(col) != 2 || !col[0].group() || len(col[0].Cards) != 2 || col[1].group() {
		t.Fatalf("Review: %+v", col)
	}
	if col[0].Key != attentionGroup("coder", "unclosed review") || col[0].Cause != "unclosed review" {
		t.Errorf("group key %q cause %q", col[0].Key, col[0].Cause)
	}
	if b.count(boardReview) != 3 {
		t.Errorf("count %d", b.count(boardReview))
	}
	in = nowIn(shellNow)
	in.forYou = []attentionItem{{Rank: rankWait, Key: "wait:coder:5", Agent: "coder", Text: "which base?"},
		{Rank: rankWait, Key: "wait:coder:6", Agent: "coder", Text: "which base?"}}
	if b := boardFor(in, false); b.forYouCount() != 2 {
		t.Errorf("For you count %d, want 2 (a group's members)", b.forYouCount())
	}
}

// §3.4: one value, For you's cards, for every reader: the column, the
// header strip, the project counts (live and read from a snapshot). An ask
// and a ready merge count; an amber merge is Merge's, a blocked request and
// a stale task are not the person's.
func TestBoardOneForYouCount(t *testing.T) {
	m := shellWith(t, 160, 45, shellConfig{}, false)
	s := shellFixture(shellNow)
	s.pause = nil
	s.asks = []bus.Ask{{ID: "a1", From: "master", Title: "go?", State: "open", Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{Question: "go?"}}}}}
	s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{
		{Head: "a" + strings.Repeat("0", 39), Subjects: []string{"ready"}, Mergeable: true, Branch: "coder/ready"},
		{Head: "b" + strings.Repeat("0", 39), Subjects: []string{"amber"}, Reasons: []string{"CI not read"}, Branch: "coder/amber"}}}
	s.requests = []request{tracked("blk", "blocked", "coder", shellNow.Add(-time.Hour)), tracked("st", "requested", "coder", shellNow.Add(-5*time.Hour))}
	s.personGates, s.planState = nil, planState{}
	for _, a := range s.agents { // nobody waits on the person: the fixture's count is the ask and the ready merge
		a.gates = nil
		if a.state == "waiting" {
			a.state = "working"
		}
	}
	m = step(t, m, pollMsg{snap: s, at: shellNow})
	for _, fl := range m.feed.feed { // the feed's own report marks are this busmon's: not in a snapshot
		if !fl.sep {
			m.markLineRead(fl.ev.ID)
		}
	}
	m.refresh()
	col := m.board.forYouCount()
	if col != 2 {
		var keys []string
		for _, c := range m.board.You {
			keys = append(keys, c.Row.Key)
		}
		t.Fatalf("For you %d, want 2 (ask + ready merge): %v", col, keys)
	}
	if got, _ := where(m.board, "merge:b"+strings.Repeat("0", 39)); got != "Review" {
		t.Errorf("the amber merge: %s", got)
	}
	q := m.headerData().strip
	if q.decide+q.merge != col || q.merge != 1 {
		t.Errorf("strip %+v, column %d", q, col)
	}
	if live := m.liveCounts(); live == nil || live.you != col {
		t.Errorf("live counts %+v, column %d", live, col)
	}
	if got := workCountsOf(m.snap, m.cfg.self, m.now).you; got != col {
		t.Errorf("workCountsOf %d, column %d", got, col)
	}
}

// The ACL row (aclsync_view.go): the person's yes is For you's; a drift
// the yes cannot apply is Blocked's.
func TestBoardACL(t *testing.T) {
	for name, c := range map[string]struct {
		v    aclView
		want string
	}{
		"the person's": {aclViewOf(t, aclJSONDrift), "off"}, // a chat card, no Board card (board-redesign §4.3)
		"blocked":      {aclViewOf(t, aclJSONBlocked), "Blocked"},
	} {
		in := nowIn(shellNow)
		in.acl = c.v
		if got, _ := where(boardFor(in, false), aclNowKey); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// recordPlace, record by record, for the records a row never holds alone
// in the fixtures above (a thread in review beside its gate).
func TestRecordPlace(t *testing.T) {
	for _, c := range []struct {
		rec  nowRecord
		want boardPlace
	}{
		{nowRecord{Kind: "thread", Word: "review", Section: nowInProgress}, placeReview},
		{nowRecord{Kind: "thread", Word: "review", Section: nowNeedsYou}, placeForYou},
		{nowRecord{Kind: "thread", Word: "sent", Section: nowOther}, placeOther},
		{nowRecord{Kind: "gate", Word: "review", Section: nowInProgress}, placeReview},
		{nowRecord{Kind: "acl", Word: "confirm", Section: nowNeedsYou}, placeForYou},
		{nowRecord{Kind: "acl", Word: "blocked", Section: nowAttention}, placeBlocked},
		{nowRecord{Kind: "request", Word: "superseded", Section: nowOther}, placeOther},
	} {
		if got, _, ok := recordPlace(c.rec, false); got != c.want || !ok {
			t.Errorf("%s/%s: %v %v, want %v", c.rec.Kind, c.rec.Word, got, ok, c.want)
		}
	}
}

// foureyes' kanban-3 nit M3: an approved head the queue holds only as
// Undelivered places a request in Merge while it waits; a done request
// whose approval is only there is Done's (q.waiting()).
func TestBoardUndeliveredMerge(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("und", "accepted", "coder", shellNow.Add(-time.Hour))}
	in.merge = bus.MergeQueueRecord{Undelivered: []bus.MergeUndelivered{{Subject: "und", Head: "f" + strings.Repeat("0", 39)}}}
	if got, _ := where(boardFor(in, false), "task:und"); got != "Review" {
		t.Errorf("accepted, approval undelivered: %s, want Review (Merge's)", got)
	}
	in.requests[0].State = "done"
	if got, _ := where(boardFor(in, false), "task:und"); got != "Done" {
		t.Errorf("done, approval undelivered: %s, want Done", got)
	}
}

// foureyes' kanban-3 nit M1b: a ready merge sharing its card with another
// For you record (a wait on the same task) is a decide in the strip, not a
// merge; the total is For you's count either way.
func TestBoardStripMergeOrDecide(t *testing.T) {
	merge := nowRecord{Kind: "merge", ID: "a" + strings.Repeat("0", 39), Section: nowNeedsYou, Word: "merge", mergeable: true}
	wait := nowRecord{Kind: "foryou", ID: "wait:coder:1", Section: nowNeedsYou, Word: "wait"}
	for _, c := range []struct {
		name          string
		recs          []nowRecord
		decide, merge int
	}{
		{"a ready merge alone", []nowRecord{merge}, 0, 1},
		{"a ready merge and a wait", []nowRecord{merge, wait}, 1, 0},
		{"a wait alone", []nowRecord{wait}, 1, 0},
	} {
		b := boardOf(nowModel{Rows: []nowRow{{Key: "task:x", Owner: "coder", Records: c.recs}}}, nowInput{}, false)
		q := b.strip(0)
		if q.decide != c.decide || q.merge != c.merge || q.decide+q.merge != b.forYouCount() {
			t.Errorf("%s: strip %+v, For you %d", c.name, q, b.forYouCount())
		}
	}
}

// foureyes' kanban-3 nit M2: a notice thread is off the Board without the
// filter all (or notices), in In progress's other fold with it.
func TestBoardNoticeNeedsAll(t *testing.T) {
	nm := nowModel{Rows: []nowRow{{Key: "thr:n1", Owner: "coder", Notice: true,
		Records: []nowRecord{{Kind: "thread", ID: "n1", Section: nowOther, Word: "notice"}}}}}
	if got, _ := where(boardOf(nm, nowInput{}, false), "thr:n1"); got != "off" {
		t.Errorf("without all: %s", got)
	}
	if got, _ := where(boardOf(nm, nowInput{}, true), "thr:n1"); got != "other" {
		t.Errorf("with all: %s", got)
	}
}

// foureyes' kanban-3 nit M6b: a card whose owner is no valid name folds
// with nothing; a valid owner and a cause make the group key.
func TestCardGroupNeedsAValidOwner(t *testing.T) {
	row := nowRow{Phrase: "unclosed review: no gate open"}
	if k := cardGroup(boardCard{Owner: "Not A Name!", Row: row}); k != "" {
		t.Errorf("an invalid owner groups: %q", k)
	}
	if k := cardGroup(boardCard{Owner: "", Row: row}); k != "" {
		t.Errorf("no owner groups: %q", k)
	}
	if k := cardGroup(boardCard{Owner: "coder", Row: row}); k != attentionGroup("coder", "unclosed review") {
		t.Errorf("a valid owner: %q", k)
	}
	if k := cardGroup(boardCard{Owner: "coder", Row: nowRow{}}); k != "" {
		t.Errorf("no cause groups: %q", k)
	}
}

// board-redesign §3.1: an item never places a card. Every case that was For
// you's carries its items in b.You once, and stands in its stage's column, or
// off the Board when it has no stage; no other case has an item.
func TestBoardItemsNeverPlaceACard(t *testing.T) {
	items := map[string]bool{}
	for _, k := range []string{"ask:a9", "task:tp", "wait:coder:5", "report:r1", "plan:t1", "plan:t2", "plan-draft:v9",
		nowBaseKey, "merge:" + "e" + strings.Repeat("0", 39), "plan:t13", "task:p1", "task:p4",
		"thr:" + msID(shellNow.Add(-10*time.Minute)), "thr:" + msID(shellNow.Add(-time.Hour)), nowPromoteKey + "d" + strings.Repeat("0", 39)} {
		items[k] = true
	}
	stageCol := map[boardPlace]string{placeInProgress: "In progress", placeQueued: "In progress", placeReview: "Review",
		placeMerge: "Review", placeBlocked: "Blocked", placeDone: "Done"}
	seen := 0
	for _, c := range boardCases() {
		t.Run(c.name, func(t *testing.T) {
			in := nowIn(shellNow)
			c.build(&in)
			b := boardFor(in, false)
			var you []boardCard
			for _, cd := range b.You {
				if cd.Row.Key == c.key {
					you = append(you, cd)
				}
			}
			if !items[c.key] {
				if len(you) != 0 {
					t.Fatalf("%s has items %+v", c.key, you[0].Attn)
				}
				return
			}
			seen++
			if len(you) != 1 || len(you[0].Attn) == 0 {
				t.Fatalf("%s in b.You %d times, want once with its items", c.key, len(you))
			}
			got, _ := where(b, c.key)
			card := you[0]
			switch {
			case !card.staged(): // no card: master's chat holds its items (board-redesign §3.1, §4.1)
				if got != "off" {
					t.Errorf("no stage, items: %s, want off the Board", got)
				}
			case got != stageCol[card.Stage]:
				t.Errorf("stage %v drawn in %s, want %s", card.Stage, got, stageCol[card.Stage])
			}
		})
	}
	if seen != len(items) {
		t.Errorf("%d cases with items, want %d: a key above names no case", seen, len(items))
	}
}
