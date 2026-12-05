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
	workInput                              // For you, the request groups, the board, the plan, the agents, the pilot, now
	asks              []bus.Ask            // the open asks
	merge             bus.MergeQueueRecord // its items and its blocked rows
	personGates       map[string]string    // the gates holding the person, by ref
	cmds              []bus.Event          // the retained cmd stream: the escalations
	self              string               // the person running busmon
	acl               aclView              // the broker ACL drift (aclsync.go): a host's, not the project's
	noAccept, noReply time.Duration        // board.no_accept_after, board.no_reply_after
}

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
}

// nowReview is a review's count at its head (§4.3, the person's Q6).
type nowReview struct {
	Head      string
	Approvers []string // a: the head's current approvers
	Asked     []string // n: the reviewers asked at the head
	Unplaced  []string // gates on the subject naming no head: "head not named"; the count reads a/?
	NoLedger  bool     // no count: "review count needs the verdict ledger, read with a loaded plan"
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
	Key      string
	Section  nowSection
	Subject  string
	Owner    string
	State    string
	Note     string
	Prio     string
	At       time.Time // the newest record's
	Hidden   bool      // an untracked thread between agents: shown with the filter all
	Notice   bool      // a notice thread: shown with the filter notices
	Between  bool      // every record with two parties is between agents
	Records  []nowRecord
	Review   *nowReview
	since    time.Time // the oldest record's
	planIdx  int       // its plan row's index, -1 none
	reviewOf *request  // its tracked request in review
	request  *request  // its tracked request: the stage column, + and -
}

// nowModel is the computed tab, and the counters others read (§4.1).
type nowModel struct {
	Rows []nowRow // sorted: by section, then each section's order
	you  []workItem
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
	b.addACL()
	m := nowModel{you: youOf(in.workInput)}
	for _, k := range b.order {
		m.Rows = append(m.Rows, b.finish(b.rows[k]))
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
		row.Subject, row.planIdx = r.Task.ID+" "+r.Task.Title, i
		if row.Owner == "" {
			row.Owner = r.Task.Owner
		}
		if r.Ask != "" {
			b.asks[r.Ask] = key
		}
		rec := nowRecord{Kind: "plan", ID: r.Task.ID, Section: nowOther, Word: "next", At: msTime(r.LastFact)}
		person := r.Task.Owner == plan.Person
		switch {
		case r.State == plan.Done:
			rec.Section, rec.Word = nowDone, "done"
		case person && (r.State == plan.Waiting || r.State == plan.Blocked) && r.Ask == "":
			rec.Section, rec.Word, rec.rank = nowNeedsYou, "decide", rankMerge+1
		case r.State == plan.Upcoming && len(r.WaitingOn) > 0:
			rec.Section, rec.Word = nowWaiting, "waits "+r.WaitingOn[0]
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
		row.Records = append(row.Records, nowRecord{Kind: "ask", ID: a.ID, Section: nowNeedsYou, Word: "ask",
			At: msTime(a.CreatedAt), From: a.From, To: b.in.self, rank: rankAsk})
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
			row.Records = append(row.Records, nowRecord{Kind: "merge", ID: it.Head, Section: nowNeedsYou, Word: "merge",
				Note: strings.Join(it.Reasons, ", "), At: msTime(it.ApprovedAt), rank: rankMerge})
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
		case rankWait:
			row := b.row(it.Key)
			row.Subject, row.Owner = cmp.Or(it.Text, it.Agent+" waits"), it.Agent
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
				At: bus.IDTime(ref), From: g.Challenger, To: reviewer})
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
	for _, e := range b.in.cmds {
		if e.Kind == "cmd" && e.Type == bus.CmdEscalation && bus.ValidName(e.Agent) {
			if old, ok := newest[e.Agent]; !ok || bus.IDLess(old.ID, e.ID) {
				newest[e.Agent] = e
			}
		}
	}
	for _, agent := range slices.Sorted(maps.Keys(newest)) {
		e := newest[agent]
		at := bus.IDTime(e.ID)
		if a := b.in.agents[agent]; a != nil && !at.After(a.stateAt) {
			continue // the agent spoke since: the dispatch is not failing now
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

func (b *nowBuilder) addMaster() {
	if masterDown(b.in.agents, b.in.pilot) {
		row := b.row("master:down")
		row.Subject, row.Owner = "master is down: no request can be cancelled or reassigned", b.in.pilot
		row.Records = append(row.Records, nowRecord{Kind: "master", ID: b.in.pilot, Section: nowAttention, Word: "down", At: b.in.now, alertAt: b.in.now})
	}
}

// finish derives the row's section, word, flags and times from its records.
func (b *nowBuilder) finish(r *nowRow) nowRow {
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
	if r.reviewOf != nil {
		r.Review = b.review(*r.reviewOf)
		if r.State == "review" {
			r.State = r.Review.word()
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
	return *r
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
	current := p.loaded && p.in.VerdictsOK && !p.failed["verdicts"]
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
