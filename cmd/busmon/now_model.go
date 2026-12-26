package main

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Now tab's model (busmon-three-tabs §4.1, §4.2, §4.3): one row per
// subject, built from records busmon already reads, none merged or
// rewritten. A row joins its records by key only, never by text:
//
//	task:<id>   a board entry, its tracked request, the plan row naming it,
//	            its gates (by gate subject), its merge items (by Subjects),
//	            its asks (by the ask's task)
//	ask:<id>    an open ask that names no task
//	merge:<h>   a merge item whose subjects name no board task
//	thr:<id>    an untracked thread with no task (the Requests classifier),
//	            a gate's challenge (its ref) when its subject is no task
//	esc:<id>    a dispatcher escalation joined to nothing else
//	plan:<id>   a plan task with no board entry yet
//	promote:<sha> master's open promotion, its ask joined (busmon-future §6)
//
// and, for a record that names nothing the model finds, its own key: a
// For you wait item's, master:down. nowOf is pure: no read (§8.4).

// nowSection is a row's section, in precedence: the lower, the higher.
type nowSection int

const (
	nowNeedsYou nowSection = iota
	nowAttention
	nowInProgress
	nowWaiting
	nowOther
	nowDone // shown with d only
)

func (s nowSection) String() string {
	return [...]string{"Needs you", "Needs attention", "In progress", "Waiting", "Other open", "Done"}[s]
}

// nowInput is the snapshot the poll already holds.
type nowInput struct {
	workInput                                    // For you, the request groups, the board, the plan, the agents, the pilot, now
	asks              []bus.Ask                  // the open asks
	merge             bus.MergeQueueRecord       // its items and its blocked rows
	yes               mergeYeses                 // the person's yeses to merge its rows (dev-review §F)
	ciHist            map[string]bus.CIHistEntry // each head's finished checks ({p}:cihist): the progress's CI step
	personGates       map[string]string          // the gates holding the person, by ref
	cmds              []bus.Event                // the retained cmd stream: the escalations
	self              string                     // the person running busmon
	acl               aclView                    // the broker ACL drift (aclsync.go): a host's, not the project's
	noAccept, noReply time.Duration              // board.no_accept_after, board.no_reply_after
	draft             *bus.PlanDraft             // the plan draft that waits the person's typed yes, nil none (busmon-future §4.2)
	promote           *bus.PromoteRecord         // master's open promotion ({p}:promote:open), nil none (busmon-future §6)
	baseOffer         string                     // the delivery base offer's words, "" none: For you's row before (busmon-future §4.3)
	chats             []chatReply                // master's replies the chat has not shown, each naming a card (board-plan-refinements §7)
}

// nowBaseKey is the delivery base offer's row.
const nowBaseKey = "base:offer"

// nowRecord is one record a row joined, and what it qualifies the row for.
type nowRecord struct {
	Kind     string // request, board, plan, ask, merge, gate, thread, foryou, escalation, master
	ID       string // its own id: the task, plan task, ask, head, gate ref, thread, For you key, entry
	Section  nowSection
	Word     string // the state word it gives
	Note     string // an alert's text, a blocked reason
	At       time.Time
	From, To string // a record between two parties; "" when it has none
	rank     int    // Needs you: For you's rank
	alertAt  time.Time
	say      string // the row's plain words when this record leads it (busmon-future §4.2), "" the kind's
	// What the Board places it by (busmon-kanban §3.2): a merge item's
	// Mergeable, a plan task's state.
	mergeable bool
	yes       mergeYesState // a merge item's: what the person's yes to it says
	plan      plan.State
	pr        int    // a merge item's PR number, 0 for a branch with none
	task      string // the task an ask or a report names, on the board or not
}

// nowReview is a review's count at its head (§4.3, the person's Q6).
type nowReview struct {
	Head      string
	Waits     []string  // the reviewers holding an open gate at the head (now-tab-readability)
	WaitsAt   time.Time // the oldest of those gates
	Rejected  []string  // the reviewers whose newest verdict at the head is a reject (with the ledger)
	Approvers []string  // a: the head's current approvers
	Asked     []string  // n: the reviewers asked at the head
	Unplaced  []string  // gates on the subject naming no head: "head not named"; the count reads a/?
	NoLedger  bool      // no count: "review count needs the verdict ledger, read with a loaded plan"
}

// word is the review's state word.
func (r *nowReview) word() string {
	if r == nil || r.NoLedger || (len(r.Asked) == 0 && len(r.Unplaced) == 0) {
		return "review"
	}
	if len(r.Unplaced) > 0 {
		return "review " + strconv.Itoa(len(r.Approvers)) + "/?"
	}
	return "review " + strconv.Itoa(len(r.Approvers)) + "/" + strconv.Itoa(len(r.Asked))
}

// nowRow is one row of Now.
type nowRow struct {
	Key        string
	Section    nowSection
	Subject    string
	Owner      string
	State      string
	Note       string
	Prio       string
	At         time.Time // the newest record's
	Hidden     bool      // an untracked thread between agents: shown with the filter all
	Notice     bool      // a notice thread: shown with the filter notices
	Between    bool      // every record with two parties is between agents
	Records    []nowRecord
	Review     *nowReview
	System     bool          // a health alert, no task's (master down, an escalation joined to nothing): the banner's
	Phrase     string        // the row in plain words, no id or SHA (now-tab-readability)
	Actions    []string      // the keys that act on it next: "i nudge coder2", "! answer"
	Blocker    string        // Waiting's group: the task it waits on
	Mergeable  bool          // a merge item of the row is ready to merge (the Flow line's merge-ready, busmon-future §5)
	ReviewLine string        // the drawer's review line: the count, approvers and asked, in words
	since      time.Time     // the oldest record's
	planIdx    int           // its plan row's index, -1 none
	reviewOf   *request      // its tracked request in review
	request    *request      // its tracked request: the stage column, + and -
	progress   *cardProgress // a tracked request's eight steps (board-plan-chat-r3 §3.1); nil untracked
}

// nowModel is the computed tab, and the counters others read (§4.1).
type nowModel struct {
	Rows []nowRow // sorted: by section, then each section's order
	you  []workItem
	// Cleanup are the rows /cleanup is for (cleanup.go).
	Cleanup []cleanupItem
}

// youCount, decideCount and strip are workModel's, over the same YOU (youOf).
func (n nowModel) youCount() int { return len(n.you) }

func (n nowModel) decideCount() int { return workModel{You: n.you}.decideCount() }

func (n nowModel) strip(unread int) queueStrip { return workModel{You: n.you}.strip(unread) }

type nowBuilder struct {
	in    nowInput
	rows  map[string]*nowRow
	order []string
	board map[string]request         // board tasks by id
	asks  map[string]string          // ask id -> the plan row's key that names it
	merge map[string][]bus.MergeItem // board task -> its merge items, blocked rows after
	gates map[string][]nowGate       // gate subject -> its gates, for the review count
}

// nowPromoteKey starts the promotion's row key: promote:<sha>.
const nowPromoteKey = "promote:"

// nowPromote: r is master's open promotion's row.
func nowPromote(r nowRow) bool { return strings.HasPrefix(r.Key, nowPromoteKey) }

// nowGate is an open gate: its reviewer and its challenge's text.
type nowGate struct{ Reviewer, Ref, Text string }

func nowOf(in nowInput) nowModel {
	b := &nowBuilder{in: in, rows: map[string]*nowRow{}, board: map[string]request{}, asks: map[string]string{},
		merge: map[string][]bus.MergeItem{}, gates: map[string][]nowGate{}}
	for _, r := range in.requests {
		b.board[r.Task] = r
	}
	b.addBoard()
	b.addPlan()
	b.addAsks()
	b.addMerges()
	b.addForYou()
	b.addThreads()
	b.addGates()
	b.addEscalations()
	b.addMaster()
	b.addChats()
	b.addACL()
	if in.baseOffer != "" { // For you's row before: a Needs you row, enter opens its dialog (busmon-future §4.3)
		row := b.row(nowBaseKey)
		row.Subject = "delivery base"
		row.Records = append(row.Records, nowRecord{Kind: "base", ID: nowBaseKey, Section: nowNeedsYou, Word: "decide",
			At: in.now, rank: rankAsk, say: "delivery base: " + nowFirstLine(in.baseOffer)})
	}
	m := nowModel{you: youOf(in.workInput)}
	for _, k := range b.order {
		m.Rows = append(m.Rows, b.finish(b.rows[k]))
	}
	m.Cleanup = cleanupItems(m.Rows, in)
	if row, ok := b.addCleanup(m.Cleanup); ok {
		m.Rows = append(m.Rows, row)
	}
	sortNow(m.Rows)
	return m
}

// row is key's row, made on first use.
func (b *nowBuilder) row(key string) *nowRow {
	r := b.rows[key]
	if r == nil {
		r = &nowRow{Key: key, planIdx: -1}
		b.rows[key] = r
		b.order = append(b.order, key)
	}
	return r
}

// taskKey is a board task's row key, "" when the board has no such task.
func (b *nowBuilder) taskKey(task string) string {
	if _, ok := b.board[task]; ok && task != "" {
		return "task:" + task
	}
	return ""
}

// heldTaskKey is the row of the one task agent holds, its accepted
// tracked request on the board; "" when it holds none or more than one
// (which one is unknown: no join, board-plan-refinements §3.4). The
// acceptance is the agent's own declaration, never a shared name.
func (b *nowBuilder) heldTaskKey(agent string) string {
	key := ""
	for _, r := range b.in.requests {
		if !r.Tracked || r.State != "accepted" || reqOwner(r) != agent {
			continue
		}
		if key != "" {
			return ""
		}
		key = b.taskKey(r.Task)
	}
	return key
}

func (b *nowBuilder) addBoard() {
	o := boardOpts{noAccept: b.in.noAccept, noReply: b.in.noReply, agents: b.in.agents}
	for _, q := range b.in.requests {
		r := q
		row := b.row("task:" + r.Task)
		row.Subject, row.Owner, row.Prio = r.Task, reqOwner(r), r.Priority
		at := r.Created
		if at.IsZero() {
			at = r.Updated
		}
		if !r.Tracked {
			rec := nowRecord{Kind: "board", ID: r.Task, Section: nowOther, Word: r.State, At: r.Updated}
			if r.State == "done" {
				rec.Section, rec.Word = nowDone, "done"
			}
			row.Records = append(row.Records, rec)
			continue
		}
		row.request = &r
		rec := func(sec nowSection, word, note string) nowRecord {
			return nowRecord{Kind: "request", ID: r.Task, Section: sec, Word: word, Note: note, At: at, From: r.From, To: target(r)}
		}
		parallel := func(note string) string { // sibling-enforce §3: the exception in plain sight (§9: the Board row's)
			if r.Parallel == "" {
				return note
			}
			if note != "" {
				note += " " + GlyphNone + " "
			}
			return note + "parallel: " + r.Parallel
		}
		var recs []nowRecord
		alert, alertAt := boardAlert(r, b.in.now, o)
		switch {
		case !r.waiting(): // done or superseded: Done, whatever else it says (§4.2; foureyes on busmon-tabs-2a)
			note := ""
			if r.ClosedUnaccepted != "" {
				note = "closed, nothing delivered (" + r.ClosedUnaccepted + ")"
			}
			recs = append(recs, rec(nowDone, "done", note))
		default:
			if r.State == "blocked" {
				recs = append(recs, rec(nowAttention, "blocked", r.BlockedReason))
			}
			if alert != "" {
				word := "stale"
				if strings.HasPrefix(alert, "body lost") {
					word = "body lost"
				}
				a := rec(nowAttention, word, alert)
				a.alertAt = alertAt
				recs = append(recs, a)
			}
			if r.Delivery == "missing" || r.Delivery == "expired" {
				recs = append(recs, rec(nowAttention, "failed", "delivery "+r.Delivery))
			}
			if b.in.self != "" && target(r) == b.in.self && r.State == "requested" {
				a := rec(nowNeedsYou, "ask", "")
				a.rank = rankAsk
				recs = append(recs, a)
			}
			switch r.State {
			case "accepted", "working":
				recs = append(recs, rec(nowInProgress, "accepted", parallel("")))
			case "review":
				recs = append(recs, rec(nowInProgress, "review", parallel("")))
				row.reviewOf = &r
			case "requested":
				recs = append(recs, rec(nowWaiting, "queued", parallel(b.in.reqs.waits[r.Task])))
			case "blocked":
			default:
				recs = append(recs, rec(nowOther, r.State, ""))
			}
		}
		row.Records = append(row.Records, recs...)
	}
}

func (b *nowBuilder) addPlan() {
	if !b.in.plan.loaded {
		return
	}
	for i, r := range b.in.plan.rows {
		key := b.taskKey(r.Task.Board)
		if key == "" {
			key = "plan:" + r.Task.ID
		}
		row := b.row(key)
		row.Subject, row.planIdx = r.Task.ID+" "+nowTitle(r.Task.ID, r.Task.Title), i
		if row.Owner == "" {
			row.Owner = r.Task.Owner
		}
		if r.Ask != "" {
			b.asks[r.Ask] = key
		}
		rec := nowRecord{Kind: "plan", ID: r.Task.ID, Section: nowOther, Word: "next", At: msTime(r.LastFact), plan: r.State}
		person := r.Task.Owner == plan.Person
		switch {
		case r.State == plan.Done:
			rec.Section, rec.Word = nowDone, "done"
		case person && (r.State == plan.Waiting || r.State == plan.Blocked) && r.Ask == "":
			rec.Section, rec.Word, rec.rank = nowNeedsYou, "decide", rankMerge+1
		case r.State == plan.Upcoming && len(r.WaitingOn) > 0:
			rec.Section, rec.Word, rec.Note = nowWaiting, "waits", "after "+r.WaitingOn[0] // the blocker in the words, the group's heading
			row.Blocker = r.WaitingOn[0]
		case r.State == plan.InProgress:
			rec.Section, rec.Word = nowInProgress, "accepted"
		case r.State == plan.Waiting, r.State == plan.Blocked:
			rec.Word = string(r.State)
		}
		row.Records = append(row.Records, rec)
	}
}

func (b *nowBuilder) addAsks() {
	for _, a := range b.in.asks {
		if a.Open() == 0 {
			continue
		}
		if d := b.in.draft; d != nil && d.Ask == a.ID && d.Plan != "" { // the draft's yes is typed on the Plan tab (busmon-future §4.2)
			row := b.row("plan-draft:" + d.Plan)
			row.Subject, row.Owner = "plan "+d.Plan+" draft", a.From
			row.Records = append(row.Records, nowRecord{Kind: "draft", ID: a.ID, Section: nowNeedsYou, Word: "decide",
				At: msTime(a.CreatedAt), From: a.From, To: b.in.self, rank: rankAsk, say: "plan " + d.Plan + " draft waits your typed yes"})
			continue
		}
		if p := b.in.promote; p != nil && p.Ask == a.ID && a.From == "master" { // the promotion: its row, words and sha from master's record, never the ask (§6.2)
			row := b.row(nowPromoteKey + p.Sha)
			row.Subject, row.Owner = "promotion to main", a.From
			row.Records = append(row.Records, nowRecord{Kind: "promote", ID: a.ID, Section: nowNeedsYou, Word: "decide",
				At: msTime(a.CreatedAt), From: a.From, To: b.in.self, rank: rankAsk, say: "release: dev " + p.Sha[:8] + " checked, promotion to main"})
			continue
		}
		key := b.asks[a.ID]
		if key == "" {
			key = b.taskKey(a.Task)
		}
		if key == "" {
			key = "ask:" + a.ID
		}
		row := b.row(key)
		if row.Owner == "" {
			row.Owner = a.From
		}
		if row.Subject == "" {
			row.Subject = a.Title
		}
		say := "asks you"
		for _, q := range a.Questions {
			if q.Answer == nil && strings.TrimSpace(q.Question) != "" {
				say = `asks you: "` + nowFirstLine(q.Question) + `"`
				break
			}
		}
		if isCleanupAsk(a, b.in.pilot) { // its table says each row's
			say = "cleanup: " + textfmt.Count(a.Open(), "row") + " to answer"
		}
		row.Records = append(row.Records, nowRecord{Kind: "ask", ID: a.ID, Section: nowNeedsYou, Word: "ask",
			At: msTime(a.CreatedAt), From: a.From, To: b.in.self, rank: rankAsk, say: say, task: a.Task})
	}
}

func (b *nowBuilder) addMerges() {
	items := append(append([]bus.MergeItem(nil), b.in.merge.Items...), b.in.merge.Blocked...)
	for _, it := range items {
		var keys []string
		for _, s := range it.Subjects {
			if k := b.taskKey(s); k != "" && !slices.Contains(keys, k) {
				keys = append(keys, k)
				b.merge[s] = append(b.merge[s], it)
			}
		}
		if len(keys) == 0 {
			keys = []string{"merge:" + it.Head}
		}
		author, _, _ := strings.Cut(it.Branch, "/")
		for _, k := range keys {
			row := b.row(k)
			if row.Owner == "" {
				row.Owner = author
			}
			if row.Subject == "" {
				row.Subject = cmp.Or(it.Title, it.Branch)
			}
			say := ""
			if it.Mergeable { // a PR in words, never a number (busmon-future §4.2)
				row.Mergeable = true
				say = cmp.Or(it.Title, it.Branch) + ": ready to merge"
				if n := len(it.Approvers); n > 0 {
					say += ", " + textfmt.Count(n, "approval")
				}
				if it.SameModel { // review-diversity §2: no approver of another family
					say += ", same-model review"
				}
			}
			section, word := nowNeedsYou, "merge"
			yes, words := b.in.yes.of(it, b.in.now)
			if yes != yesNone { // dev-review §F.2
				say = words
			}
			if yes == yesWith {
				section, word = nowInProgress, nowMerging
			}
			note := it.Reasons
			if it.SameModel {
				note = append(slices.Clip(note), "same-model review")
			}
			if l := guardrailLabel(it); l != "" { // claude-bp §2.3: the merge needs the word guardrail
				note = append(slices.Clip(note), l)
			}
			row.Records = append(row.Records, nowRecord{Kind: "merge", ID: it.Head, Section: section, Word: word,
				Note: strings.Join(note, ", "), At: msTime(it.ApprovedAt), rank: rankMerge, say: say, mergeable: it.Mergeable, yes: yes, pr: it.Number})
		}
	}
}

// gateMeta is a gate's meta by its reviewer and ref.
func (b *nowBuilder) gateMeta(reviewer, ref string) (string, bool) {
	if reviewer == b.in.self {
		m, ok := b.in.personGates[ref]
		return m, ok
	}
	if a := b.in.agents[reviewer]; a != nil {
		m, ok := a.gates[ref]
		return m, ok
	}
	return "", false
}

// gateKey is a gate's row: its subject's task, else its challenge's thread.
func (b *nowBuilder) gateKey(subject, ref string) string {
	if k := b.taskKey(subject); k != "" {
		return k
	}
	return "thr:" + ref
}

func (b *nowBuilder) addForYou() {
	for _, it := range b.in.forYou {
		switch it.Rank {
		case rankGate:
			ref := strings.TrimPrefix(it.Key, "gate:"+it.Agent+":")
			meta, _ := b.gateMeta(it.Agent, ref)
			g := bus.ParseGateMeta(meta)
			row := b.row(b.gateKey(g.Subject, ref))
			if row.Subject == "" {
				row.Subject = cmp.Or(g.Subject, it.Text)
			}
			if row.Owner == "" {
				row.Owner = it.Agent
			}
			row.Records = append(row.Records, nowRecord{Kind: "foryou", ID: it.Key, Section: nowNeedsYou, Word: "review",
				At: it.At, From: it.By, To: it.Agent, rank: rankGate})
		case rankReport: // a report sent --needs: its task's row when it names one on the board (board-plan-refinements §3.4), else its own, opened as For you opens it (busmon-future §4.2)
			row := b.row(cmp.Or(b.taskKey(it.Task), it.Key))
			if row.Subject == "" {
				row.Subject = nowFirstLine(it.Text)
			}
			if row.Owner == "" {
				row.Owner = it.Agent
			}
			row.Records = append(row.Records, nowRecord{Kind: "report", ID: it.Key, Section: nowNeedsYou, Word: "needs",
				At: it.At, From: it.Agent, To: b.in.self, rank: rankReport, say: it.Agent + " needs you: " + nowFirstLine(it.Text), task: it.Task})
		case rankWait: // the row of the task its agent holds (§3.4), else its own
			row := b.row(cmp.Or(b.heldTaskKey(it.Agent), it.Key))
			if row.Subject == "" {
				row.Subject = cmp.Or(it.Text, it.Agent+" waits")
			}
			if row.Owner == "" {
				row.Owner = it.Agent
			}
			row.Records = append(row.Records, nowRecord{Kind: "foryou", ID: it.Key, Section: nowNeedsYou, Word: "wait",
				At: it.At, From: it.Agent, To: b.in.self, rank: rankWait})
		}
	}
}

func (b *nowBuilder) addThreads() {
	for _, sec := range []reqSection{secOwed, secWait, secReviews, secDirectives, secNotices} {
		for _, g := range b.in.reqs.groups[sec] {
			for _, th := range g.Threads {
				if th.Request != nil { // a tracked thread is its board task's row
					continue
				}
				key := "thr:" + th.ID
				if th.Kind == kindChallenge {
					key = b.gateKey(th.Subject, th.ID)
				}
				row := b.row(key)
				if row.Subject == "" {
					row.Subject = th.Subject
					if th.Kind == kindDirective { // busmon-agy-p1 item 4: the drawer keeps the prose
						row.Subject = nowHeadline(th.Subject)
					}
				}
				if row.Owner == "" {
					row.Owner = th.Target
				}
				rec := nowRecord{Kind: "thread", ID: th.ID, Section: nowOther, Word: "directive", At: th.At, From: th.From, To: th.Target}
				switch {
				case sec == secOwed && th.Kind == kindChallenge:
					rec.Section, rec.Word, rec.rank = nowNeedsYou, "review", rankGate
				case sec == secOwed:
					rec.Section, rec.Word, rec.rank = nowNeedsYou, "ask", rankAsk
				case sec == secReviews:
					rec.Section, rec.Word = nowInProgress, "review"
				case sec == secWait:
					rec.Word = "sent"
				case sec == secNotices:
					rec.Word, row.Notice = "notice", true
				}
				row.Records = append(row.Records, rec)
			}
		}
	}
}

func (b *nowBuilder) addGates() {
	add := func(reviewer string, gates map[string]string) {
		for ref, meta := range gates {
			g := bus.ParseGateMeta(meta)
			if g.Subject != "" {
				b.gates[g.Subject] = append(b.gates[g.Subject], nowGate{Reviewer: reviewer, Ref: ref, Text: g.Text})
			}
			if reviewer == b.in.self || g.Challenger == b.in.self { // the person's: For you's gate row
				continue
			}
			row := b.row(b.gateKey(g.Subject, ref))
			if row.Subject == "" {
				row.Subject = cmp.Or(g.Subject, g.Text)
			}
			if row.Owner == "" {
				row.Owner = g.Challenger
			}
			row.Records = append(row.Records, nowRecord{Kind: "gate", ID: ref, Section: nowInProgress, Word: "review",
				At: b.gateAt(reviewer, ref), From: g.Challenger, To: reviewer})
		}
	}
	for _, n := range slices.Sorted(maps.Keys(b.in.agents)) {
		add(n, b.in.agents[n].gates)
	}
	if b.in.self != "" {
		add(b.in.self, b.in.personGates)
	}
}

// addEscalations joins each agent's newest escalation, when newer than the
// agent's last status ("failed dispatch"), to the open tasks it owns and the
// open threads addressed to it; joined to nothing, it is its own row.
func (b *nowBuilder) addEscalations() {
	newest := map[string]bus.Event{}
	resolved := map[string]bool{} // escalation ids a later resolved names (stale-queue-drain §2)
	for _, e := range b.in.cmds {
		if e.Kind != "cmd" {
			continue
		}
		switch {
		case e.Type == bus.CmdEscalation && bus.ValidName(e.Agent):
			if old, ok := newest[e.Agent]; !ok || bus.IDLess(old.ID, e.ID) {
				newest[e.Agent] = e
			}
		case e.Type == bus.CmdResolved && e.From == "dispatch" && e.Ref != "" && bus.IDLess(e.Ref, e.ID):
			resolved[e.Ref] = true
		}
	}
	for _, agent := range slices.Sorted(maps.Keys(newest)) {
		e := newest[agent]
		at := bus.IDTime(e.ID)
		if a := b.in.agents[agent]; a != nil && !at.After(a.stateAt) {
			continue // the agent spoke since: the dispatch is not failing now
		}
		if resolved[e.ID] {
			continue // the dispatcher ended it: no obligation left, forgotten or drained
		}
		rec := nowRecord{Kind: "escalation", ID: e.ID, Section: nowAttention, Word: "failed", Note: e.Message, At: at, alertAt: at}
		joined := false
		for _, k := range b.order {
			row := b.rows[k]
			if b.ownsOpen(row, agent) {
				row.Records = append(row.Records, rec)
				joined = true
			}
		}
		if !joined {
			row := b.row("esc:" + e.ID)
			row.Subject, row.Owner = e.Message, agent
			row.Records = append(row.Records, rec)
		}
	}
}

// ownsOpen: the row is an open task agent owns, or an open thread to it.
func (b *nowBuilder) ownsOpen(row *nowRow, agent string) bool {
	for _, rec := range row.Records {
		if rec.Section == nowDone {
			continue
		}
		switch rec.Kind {
		case "request":
			if rec.To == agent {
				return true
			}
		case "thread":
			if rec.To == agent && !row.Notice {
				return true
			}
		}
	}
	return false
}

// addChats puts master's replies on the card their exchange names
// (board-plan-refinements §7, §3.2 row 2): a c item, one per card, the
// newest reply's; a context naming no row makes none, and no row.
func (b *nowBuilder) addChats() {
	byCtx := map[string]string{}
	for _, k := range b.order {
		if ch, ok := chipOf(PanelNow, k); ok {
			byCtx[ch.ctx] = k
		}
	}
	at := map[string]int{} // row key -> its chat record's index
	for _, c := range b.in.chats {
		key, ok := byCtx[c.Context]
		if !ok {
			continue
		}
		row := b.rows[key]
		rec := nowRecord{Kind: "chat", ID: c.ID, Section: nowNeedsYou, Word: "reply", At: c.At,
			From: cmp.Or(b.in.pilot, "master"), To: b.in.self, rank: rankUnread, say: "master replied: " + nowFirstLine(c.Text)}
		if i, ok := at[key]; ok {
			if bus.IDLess(row.Records[i].ID, c.ID) {
				row.Records[i] = rec
			}
			continue
		}
		at[key] = len(row.Records)
		row.Records = append(row.Records, rec)
	}
}

// addMaster raises master's down alert. With no pilot lease held
// (autonomous mode, pilot "") master is still the agent checked, as the
// master line's masterName does.
func (b *nowBuilder) addMaster() {
	name := cmp.Or(b.in.pilot, "master")
	if masterDown(b.in.agents, name) {
		row := b.row("master:down")
		row.Subject, row.Owner = "master is down: no request can be cancelled or reassigned", name
		row.Records = append(row.Records, nowRecord{Kind: "master", ID: name, Section: nowAttention, Word: "down", At: b.in.now, alertAt: b.in.now})
	}
}

// finish derives the row's section, word, flags and times from its records.
// reviewSteps are a tracked card's review and approved steps
// (board-plan-chat-r3 §3.1), shown only: a reviewer waiting or answered at
// its head (no head recorded: a gate open on its subject), and need
// approvals or more at that head.
func (b *nowBuilder) reviewSteps(q request, need int) (asked, approved bool) {
	rv := b.review(q)
	if rv == nil {
		return false, false
	}
	asked = len(rv.Waits) > 0 || len(rv.Asked) > 0 || rv.Head == "" && len(b.gates[q.Task]) > 0
	return asked, len(rv.Approvers) > 0 && len(rv.Approvers) >= need
}

func (b *nowBuilder) finish(r *nowRow) nowRow {
	if q := r.request; q != nil && q.Tracked { // its steps, each from its field (board-plan-chat-r3 §3.1)
		p := b.progress(*q)
		r.progress = &p
	}
	if r.reviewOf != nil { // first: a review held too long is an alert (now-tab-readability)
		r.Review = b.review(*r.reviewOf)
		if rv := r.Review; len(rv.Waits) > 0 && !rv.WaitsAt.IsZero() && b.in.now.Sub(rv.WaitsAt) > nowReviewLate {
			r.Records = append(r.Records, nowRecord{Kind: "review", ID: r.reviewOf.Task, Section: nowAttention, Word: "review",
				Note: "waits " + strings.Join(rv.Waits, ", ") + " " + humanAge(b.in.now.Sub(rv.WaitsAt)), At: rv.WaitsAt, alertAt: rv.WaitsAt})
		}
		if b.unclosedReview(r) { // no one is known to review it: Needs attention, no alert (busmon-agy-fixes-1)
			for i := range r.Records {
				if rec := &r.Records[i]; rec.Kind == "request" && rec.Word == "review" {
					rec.Section, rec.Word = nowAttention, nowUnclosed
				}
			}
		}
	}
	r.Section = nowDone
	for _, rec := range r.Records {
		r.Section = min(r.Section, rec.Section)
		if rec.At.After(r.At) {
			r.At = rec.At
		}
		if !rec.At.IsZero() && (r.since.IsZero() || rec.At.Before(r.since)) {
			r.since = rec.At
		}
	}
	var top *nowRecord // the section's most urgent record: For you's rank, then the first joined
	for i := range r.Records {
		rec := &r.Records[i]
		if rec.Section == r.Section && (top == nil || (r.Section == nowNeedsYou && rec.rank < top.rank)) {
			top = rec
		}
	}
	if top != nil {
		r.State, r.Note = top.Word, top.Note
	}
	if rv := r.Review; rv != nil {
		if r.State == "review" {
			r.State = rv.word()
		}
		if !rv.NoLedger {
			r.ReviewLine = rv.word() + ": approved by " + cmpList(rv.Approvers) + "; asked " + cmpList(rv.Asked)
			if len(rv.Unplaced) > 0 {
				r.ReviewLine += "; " + strconv.Itoa(len(rv.Unplaced)) + " gate(s) name no head"
			}
		}
	}
	parties, between := 0, true
	for _, rec := range r.Records {
		if rec.From == "" && rec.To == "" {
			continue
		}
		parties++
		if !b.agent(rec.From) || !b.agent(rec.To) {
			between = false
		}
	}
	r.Between = parties > 0 && between
	r.Hidden = strings.HasPrefix(r.Key, "thr:") && r.Between && r.Section != nowAttention && r.Section != nowNeedsYou
	r.System = r.Key == "master:down" || strings.HasPrefix(r.Key, "esc:")
	if r.Section != nowWaiting {
		r.Blocker = ""
	}
	r.Phrase = nowScrub(b.phrase(r, top))
	if top != nil && top.Kind == "promote" { // the one exception to nowScrub: the person reads the sha to type the yes (§4.2)
		r.Phrase = b.phrase(r, top)
	}
	r.Actions = b.actions(r)
	return *r
}

// gateAt is when reviewer's gate ref opened, zero when that cannot be read.
// A ref is agentbus's genRef, base 36 of the challenger's UnixNano, or a
// thread's stream id given with --ref; its challenge entry's stream id, the
// broker's time, wins while the cmd stream still holds it (about a day).
func (b *nowBuilder) gateAt(reviewer, ref string) time.Time {
	for _, e := range b.in.cmds {
		if e.Kind == "cmd" && e.Type == bus.CmdChallenge && e.Ref == ref && e.Target == reviewer {
			return bus.IDTime(e.ID)
		}
	}
	if at := bus.IDTime(ref); !at.IsZero() {
		return at
	}
	n, err := strconv.ParseInt(ref, 36, 64)
	if at := time.Unix(0, n); err == nil && at.After(nowGenRefFloor) && !at.After(b.in.now.Add(time.Hour)) {
		return at
	}
	return time.Time{}
}

// nowHeadlineW is an untracked directive's headline at most, in cells.
const nowHeadlineW = 45

// nowClauseEnds end a directive's first clause (a comma does not: "From
// origin/dev, after …" is one clause).
var nowClauseEnds = []string{". ", "; ", ": ", "? ", "! ", " — ", " - "}

// nowHeadline is an untracked directive's row subject (busmon-agy-p1 item 4,
// the person's option A): its first clause, cut at a word to nowHeadlineW
// cells with an ellipsis when the clause is longer. The whole text stays in
// the drawer and on the thread's page.
func nowHeadline(s string) string {
	s = strings.TrimSpace(s)
	cut := len(s)
	for _, end := range nowClauseEnds {
		if i := clauseEnd(s, end); i > 0 && i < cut {
			cut = i
		}
	}
	h := strings.TrimRight(s[:cut], ".:;!? ")
	if h == "" {
		h = s
	}
	return cutOnWord(h, nowHeadlineW) // the Now shell's own word cut (foureyes r1 nit)
}

// nowAbbrevs are words whose period ends no clause (reviewer-codex r2: "e.g.
// update the quota defaults" read "e.g").
var nowAbbrevs = []string{"e.g", "i.e", "etc", "vs", "cf", "approx"}

// clauseEnd is the first index of end in s that ends a clause: a ". " right
// after an abbreviation (nowAbbrevs, any case) is skipped; -1 when none.
func clauseEnd(s, end string) int {
	from := 0
	for {
		i := strings.Index(s[from:], end)
		if i < 0 {
			return -1
		}
		i += from
		if end != ". " || !endsWithAbbrev(s[:i]) {
			return i
		}
		from = i + len(end)
	}
}

// endsWithAbbrev: s's last word is one of nowAbbrevs.
func endsWithAbbrev(s string) bool {
	w := strings.ToLower(s[strings.LastIndexAny(s, " (")+1:])
	for _, a := range nowAbbrevs {
		if w == a {
			return true
		}
	}
	return false
}

// nowGenRefFloor: a base-36 ref read as a time before it is no genRef.
var nowGenRefFloor = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// nowMerging is the state of a merge the person said yes to, with master.
const nowMerging = "merging"

// nowUnclosed is the state of an unclosed review (busmon-agy-fixes-1, item
// 2): the board holds the request in review, but no gate is open on it, no
// verdict counts it and no merge is ready.
const nowUnclosed = "unclosed"

// nowUnclosedPhrase is an unclosed review's words; the detail column keeps
// what follows "unclosed review: " (nowRestate).
const nowUnclosedPhrase = "unclosed review: no gate open; close the request if it merged, else challenge a reviewer"

// unclosedReview: r's request is on the board in review, yet no gate is
// open on its subject (any reviewer's, the person's too, whatever head it
// names), the ledger counts no verdict at its head and no merge of it is
// listed: the board's word outlived the review (merged under another
// subject, or never challenged).
func (b *nowBuilder) unclosedReview(r *nowRow) bool {
	rv := r.Review
	if rv == nil || r.request == nil || rv.word() != "review" || len(b.gates[r.request.Task]) > 0 {
		return false
	}
	return !slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" })
}

// nowReviewLate is how long a reviewer may hold a gate at the head before
// the review is an alert (the person: "a review older than 24h moves to
// Needs attention"). Only an open gate counts: the board's old "review"
// entries with none are no alert; they are unclosed reviews in Needs
// attention (unclosedReview, the person's directive on the ui-agy audit).
const nowReviewLate = 24 * time.Hour

// phrase is the row in plain words, from its most urgent record.
func (b *nowBuilder) phrase(r *nowRow, top *nowRecord) string {
	if top == nil {
		return ""
	}
	if top.say != "" {
		return top.say
	}
	q := r.request
	switch top.Kind {
	case "master":
		return ""
	case "escalation":
		if r.System {
			return top.Note
		}
		return "dispatch failing: " + top.Note
	case "review":
		return top.Note
	case "foryou":
		if top.Word == "wait" {
			return "waits on you"
		}
		return "asks your review"
	case "ask":
		return "asks you"
	case "merge":
		if top.Note != "" {
			return top.Note
		}
		return "ready to merge"
	case "plan":
		switch {
		case top.Word == "decide":
			return "your decision"
		case top.Word == "waits":
			return top.Note
		case top.Word == "next":
			return "next up"
		case top.Word == "accepted":
			return "in progress"
		}
	case "request":
		switch top.Word {
		case "stale":
			return nowAlertWords(top.Note)
		case "body lost":
			return "message body lost"
		case "blocked":
			if top.Note == "" {
				return "blocked"
			}
			return "blocked: " + top.Note
		case "failed":
			return "not delivered (" + strings.TrimPrefix(top.Note, "delivery ") + ")"
		case "ask":
			return "asks you"
		case "accepted":
			if q != nil && !q.Accepted.IsZero() {
				return "working, accepted " + humanAge(b.in.now.Sub(q.Accepted)) + " ago"
			}
			return "working"
		case "queued":
			p := "queued for " + r.Owner
			if top.Note != "" {
				p += " " + GlyphNone + " " + top.Note
			}
			return p
		case "review":
			return r.Review.phrase(b.in.now)
		case nowUnclosed:
			return nowUnclosedPhrase
		}
	}
	if top.Note != "" {
		return top.Note
	}
	return top.Word
}

// nowAlertWords says a board alert in plain words.
func nowAlertWords(alert string) string {
	switch {
	case strings.HasPrefix(alert, "no reply "):
		a := strings.TrimPrefix(alert, "no reply ")
		if t, ok := strings.CutSuffix(a, " since report"); ok {
			return "silent " + t + " since its report"
		}
		return "silent " + a
	case strings.HasPrefix(alert, "no acceptance "):
		return "not accepted " + strings.TrimSuffix(strings.TrimPrefix(alert, "no acceptance "), " since request") + " after sending"
	case alert == "owner lost":
		return "its agent is gone"
	}
	return alert
}

// phrase is a review's state in plain words: who it waits on and since
// when, else what it waits for.
func (r *nowReview) phrase(now time.Time) string {
	switch {
	case r == nil:
		return "in review"
	case len(r.Waits) > 0 && r.WaitsAt.IsZero(): // a gate whose age cannot be read
		return "waits " + strings.Join(r.Waits, ", ")
	case len(r.Waits) > 0: // a gate is read every poll, ledger or not
		return "waits " + strings.Join(r.Waits, ", ") + " " + humanAge(now.Sub(r.WaitsAt))
	case r.NoLedger: // no verdict read: who approved is not known here
		return "in review"
	case len(r.Rejected) > 0:
		return "changes asked by " + strings.Join(r.Rejected, ", ")
	case len(r.Approvers) > 0:
		return "approved by " + strings.Join(r.Approvers, ", ") + ", waits merge"
	}
	return "no reviewer asked"
}

// actions are the keys that act on the row next, as Now binds them.
func (b *nowBuilder) actions(r *nowRow) []string {
	switch {
	case r.System, r.Section == nowDone:
		return nil
	case nowPromote(*r):
		return []string{"v promote"}
	case slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "ask" }):
		return []string{"! answer"}
	case nowMergeAsks(*r):
		return []string{"m merge"}
	case r.Key == aclNowKey:
		return []string{"v open"}
	case !b.agent(r.Owner) || r.Owner == plan.Person: // the person's own: nobody to nudge
		return []string{"v page"}
	case r.Section == nowAttention:
		return []string{"i nudge " + r.Owner}
	}
	return []string{"i reply " + r.Owner}
}

// nowTitle is a plan task's title without a lead-in that repeats its id
// ("Cleaning up agents step 6: wake on demand" for cleaning-6-wake): the
// part before ": " goes when its first word starts the id.
func nowTitle(id, title string) string {
	lead, rest, ok := strings.Cut(title, ": ")
	if !ok || rest == "" {
		return title
	}
	first, _, _ := strings.Cut(strings.ToLower(lead), " ")
	if len(first) >= 3 && strings.HasPrefix(strings.ToLower(id), first) {
		return rest
	}
	return title
}

// busID and hexWord are what nowScrub takes out of a row's words: a bus id,
// and a hex word with a digit and a letter (a SHA or its prefix; "deadbeef"
// and "decade" are words, "2000000" a number).
var (
	busID    = regexp.MustCompile(`\b\d{10,}-\d+\b`)
	hexWord  = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	scrubEnd = map[string]bool{"at": true, "oldest": true, "of": true, "see": true, "head": true}
)

// nowScrub takes the bus ids and SHAs out of s (the person: no ids or SHAs
// on the row), and a word left dangling at a clause's end ("oldest", "at").
func nowScrub(s string) string {
	s = busID.ReplaceAllString(s, "")
	s = hexWord.ReplaceAllStringFunc(s, func(w string) string {
		if strings.ContainsAny(w, "0123456789") && strings.ContainsAny(w, "abcdef") {
			return ""
		}
		return w // a word ("deadbeef") or a number ("2000000"), foureyes' nit
	})
	// A parenthetical the ids emptied goes whole ("(at 5dab9035)"); one
	// with words left keeps its parentheses ("(request 6m)").
	s = parenGroup.ReplaceAllStringFunc(s, func(g string) string {
		words := strings.Fields(g[1 : len(g)-1])
		for len(words) > 0 && scrubEnd[words[len(words)-1]] {
			words = words[:len(words)-1]
		}
		for len(words) > 0 && scrubEnd[words[0]] {
			words = words[1:]
		}
		if len(words) == 0 {
			return ""
		}
		return "(" + strings.Join(words, " ") + ")"
	})
	s = unmatchedParens(s)
	var out []string
	for _, clause := range strings.SplitAfter(s, ",") {
		words := strings.Fields(clause)
		end := ""
		if n := len(words); n > 0 && strings.HasSuffix(words[n-1], ",") {
			words[n-1], end = strings.TrimSuffix(words[n-1], ","), ","
		}
		for len(words) > 0 && (scrubEnd[words[len(words)-1]] || words[len(words)-1] == "") {
			words = words[:len(words)-1]
		}
		if len(words) > 0 {
			out = append(out, strings.Join(words, " ")+end)
		}
	}
	return strings.Trim(strings.Join(out, " "), " ,;:")
}

// parenGroup is one innermost parenthetical.
var parenGroup = regexp.MustCompile(`\([^()]*\)`)

// unmatchedParens is s without the parentheses that close or open nothing.
func unmatchedParens(s string) string {
	drop := map[int]bool{}
	var open []int
	for i, r := range s {
		switch r {
		case '(':
			open = append(open, i)
		case ')':
			if len(open) == 0 {
				drop[i] = true
			} else {
				open = open[:len(open)-1]
			}
		}
	}
	for _, i := range open {
		drop[i] = true
	}
	if len(drop) == 0 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if !drop[i] {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// agent: a name that is an agent, not the person and not empty.
func (b *nowBuilder) agent(name string) bool { return name != "" && name != b.in.self }

// headWord is a head token: a whole word of 7 to 40 lowercase hex
// characters (the person's Q6). For display only: nothing but the count
// reads it, and an approval's binding stays on the full SHA.
var headWord = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)

// review is a request's count at its head (§4.3).
func (b *nowBuilder) review(r request) *nowReview {
	var item *bus.MergeItem
	for i, it := range b.merge[r.Task] {
		if r.Commit == "" || it.Head == r.Commit {
			item = &b.merge[r.Task][i]
			break
		}
	}
	head := r.Commit
	if head == "" && item != nil {
		head = item.Head
	}
	rv := &nowReview{Head: head}
	if head == "" {
		rv.NoLedger = true
		return rv
	}
	p := b.in.plan
	current := p.in.VerdictsOK && !p.failed["verdicts"] // the ledger is read with or without a plan (board-plan-chat-r3 §3.1)
	// the heads the subject is known to have had: its ledger verdicts' (with
	// the ledger), its merge items' Head and ApprovedHead (r4b, foureyes r4)
	var known []string
	if current {
		for _, v := range p.ledger[r.Task] {
			known = appendNew(known, v.Head)
		}
	}
	for _, it := range b.merge[r.Task] {
		known = appendNew(appendNew(known, it.Head), it.ApprovedHead)
	}
	var counted []string
	for _, g := range b.gates[r.Task] {
		named, old := false, false
		for _, w := range headWord.FindAllString(g.Text, -1) {
			if strings.HasPrefix(head, w) {
				named = true
			}
			for _, k := range known {
				if k != "" && k != head && strings.HasPrefix(k, w) {
					old = true
				}
			}
		}
		switch {
		case named: // a text naming the old head and the current one counts
			counted = appendNew(counted, g.Reviewer)
			rv.Waits = appendNew(rv.Waits, g.Reviewer)
			if at := b.gateAt(g.Reviewer, g.Ref); !at.IsZero() && (rv.WaitsAt.IsZero() || at.Before(rv.WaitsAt)) {
				rv.WaitsAt = at
			}
		case !old: // no token, or none prefixing a head the subject had
			rv.Unplaced = append(rv.Unplaced, g.Ref)
		}
	}
	switch {
	case current:
		vs := p.ledger[r.Task]
		rv.Approvers = bus.CurrentApprovers(vs, head)
		for _, v := range bus.Conclusive(vs) {
			if v.Head == head {
				rv.Asked = appendNew(rv.Asked, v.Reviewer)
				if v.Decision == "reject" && !slices.Contains(rv.Approvers, v.Reviewer) {
					rv.Rejected = appendNew(rv.Rejected, v.Reviewer)
				}
			}
		}
	case item != nil && item.Head == head && item.Approval == "":
		rv.Approvers = item.Approvers
		rv.Asked = append([]string(nil), item.Approvers...)
	default:
		rv.NoLedger = true
		return rv
	}
	for _, c := range counted {
		rv.Asked = appendNew(rv.Asked, c)
	}
	sort.Strings(rv.Unplaced)
	sort.Strings(rv.Waits)
	return rv
}

// sortNow orders the rows: by section, then each section's rule (§4.2).
func sortNow(rows []nowRow) {
	prio := func(p string) int {
		switch p {
		case "high":
			return 0
		case "low":
			return 2
		}
		return 1
	}
	rank := func(r nowRow) int {
		best := rankUnread + 1
		for _, rec := range r.Records {
			if rec.Section == nowNeedsYou {
				best = min(best, rec.rank)
			}
		}
		return best
	}
	alertAt := func(r nowRow) time.Time {
		var at time.Time
		for _, rec := range r.Records {
			if rec.Section == nowAttention {
				t := rec.alertAt
				if t.IsZero() {
					t = rec.At
				}
				if at.IsZero() || (!t.IsZero() && t.Before(at)) {
					at = t
				}
			}
		}
		return at
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Section != b.Section {
			return a.Section < b.Section
		}
		switch a.Section {
		case nowNeedsYou: // For you's rank, then age
			if ra, rb := rank(a), rank(b); ra != rb {
				return ra < rb
			}
			if !a.since.Equal(b.since) {
				return a.since.Before(b.since)
			}
		case nowAttention: // the oldest alert first (Board's rule)
			if aa, ab := alertAt(a), alertAt(b); !aa.Equal(ab) {
				return aa.Before(ab)
			}
		case nowInProgress, nowWaiting: // priority, then the oldest first
			if pa, pb := prio(a.Prio), prio(b.Prio); pa != pb {
				return pa < pb
			}
			if !a.since.Equal(b.since) {
				return a.since.Before(b.since)
			}
		case nowOther: // the plan's file order, the others after it, oldest first
			if (a.planIdx < 0) != (b.planIdx < 0) {
				return a.planIdx >= 0
			}
			if a.planIdx != b.planIdx {
				return a.planIdx < b.planIdx
			}
			if !a.since.Equal(b.since) {
				return a.since.Before(b.since)
			}
		case nowDone: // the newest first
			if !a.At.Equal(b.At) {
				return a.At.After(b.At)
			}
		}
		return a.Key < b.Key
	})
}

func appendNew(xs []string, x string) []string {
	if slices.Contains(xs, x) {
		return xs
	}
	return append(xs, x)
}
