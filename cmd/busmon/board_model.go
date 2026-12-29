package main

import (
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/plan"
)

// The Board's model (busmon-kanban §3, board-redesign §3.1): Now's rows
// (nowOf) placed in columns from their records, never from their
// section or their words. A row goes to its stage's column, the first whose
// rule holds in placement precedence Blocked > Merge > Review > In progress.
// A card with an entry (something that waits for the person) is amber and first
// in its stage's column, never in Blocked, Done or the Queue (entryPlace); what
// has no stage has no card, the For you line names it (redesign plan §4.1).
// Health records place nothing: they mark the card (§3.2).

// boardCol is a column; boardColsOf has their drawing order. The zero one,
// In progress, is the column selected at startup.
type boardCol int

const (
	boardInProgress boardCol = iota
	boardReview
	boardMerge // approved; one that waits for the person's merge is amber
	boardBlocked
	boardDone // drawn with d only
	boardCols
)

func (c boardCol) String() string {
	return [...]string{"In progress", "Review", "Merge", "Blocked", "Done"}[c]
}

// boardPlace is what a record says of its row's place, in placement
// precedence: the lower wins.
type boardPlace int

const (
	placeForYou boardPlace = iota // an item: no stage, no column
	placeBlocked
	placeMerge
	placeReview
	placeInProgress
	placeQueued // the Queue drawer's, "▸ Queue · N queued" (board-v3-plan §4)
	placeOther  // In progress's second fold, "› N other open": a thread with no stage
	placeDone
	placeOff  // not on the board: Plan's rows, the alert line's
	placeNone // places nothing: a health mark
)

var placeCol = map[boardPlace]boardCol{placeBlocked: boardBlocked, placeMerge: boardMerge,
	placeReview: boardReview, placeInProgress: boardInProgress, placeDone: boardDone}

// boardMark is a health mark on a card: an amber ⚠ and its note (§3.2).
type boardMark struct{ Word, Note string }

// attnItem is one thing a card asks of the person (board-plan-refinements
// §3.1): recomputed from the sources at every poll, never stored. Key is
// the source's own id; Need what to answer; Jump the key that gets there.
type attnItem struct {
	Key, Kind, Agent string
	Since            time.Time
	Need, Jump       string
}

// attnOf is a For you record's item. A review gate's agent is its
// challenger (From); every other record's sender is From too.
func attnOf(rec nowRecord) attnItem {
	jump := "enter"
	switch rec.Kind {
	case "ask":
		jump = "!"
	case "merge":
		jump = "m"
	case "thread", "chat":
		jump = "c"
	case "foryou":
		if rec.Word == "wait" {
			jump = "t"
		}
	}
	return attnItem{Key: rec.ID, Kind: rec.Kind, Agent: rec.From, Since: rec.At, Need: rec.Word, Jump: jump}
}

// boardCard is one row on the board: its workflow stage, and the items it
// asks of the person (board-plan-refinements §2). It is in its stage's
// column whatever its items (board-redesign §3.1); nothing stores the column.
type boardCard struct {
	Row    nowRow
	Col    boardCol
	Stage  boardPlace  // the minimum place of its records, items left out; placeNone when it has none
	Attn   []attnItem  // its attention records, each by its source key: the head's ◆
	Owner  string      // the row's, or master's for a plan answer master is to record
	Marks  []boardMark // ⚠
	Queued bool        // a queued row drawn as a card: its mark must not hide in the fold
	merge  bool        // its items are only a merge the person's m may do (the strip's merge chip)
	next   boardPlace  // Merge or Review when one of its records gives it, Merge first: where a blocked card with an entry goes; else placeNone
}

// entry says the item waits for the person: any but master's chat reply,
// which is a message of the thread already (board-plan-chat-r3 §7.6).
func (a attnItem) entry() bool { return a.Kind != "chat" }

// waits says the card has an entry on the For you line.
func (c boardCard) waits() bool { return slices.ContainsFunc(c.Attn, attnItem.entry) }

// entryPlace is the column's place of a card with an entry (board-plan-chat-r3
// §7.6's table): its stage's; Blocked gives way to Merge or Review, else to In
// progress, where the Queue's and Done's go too: an entry is never hidden.
func (c boardCard) entryPlace() boardPlace {
	switch c.Stage {
	case placeNone:
		if !slices.ContainsFunc(c.Attn, func(a attnItem) bool { return a.Kind == "plan" }) {
			return placeNone
		} // the person's own plan task: theirs to do, with no stage of the team's (redesign plan §4.1)
	case placeMerge, placeReview, placeOff:
		return c.Stage
	case placeBlocked:
		if c.next != placeNone {
			return c.next
		}
	}
	return placeInProgress
}

// boardItem is a column's entry: one card, or a group of boardGroupMin or
// more with the same cause word (board-plan-chat-r3 §1.1).
type boardItem struct {
	Key   string // the card's row key, or the group's: its column and cause word
	Cause string // a group's: its cards' record word
	Cards []boardCard
}

// boardGroupMin is the fewest cards a group folds (board-plan-chat-r3 §1.1).
const boardGroupMin = 3

// group says the item is a group card.
func (it boardItem) group() bool { return len(it.Cards) > 1 }

// boardModel is the board: its columns, and the Queue drawer's two lists.
type boardModel struct {
	Cols   [boardCols][]boardItem
	Queued []boardCard // requested, or a plan task waiting on another: the Queue drawer's (board-v3-plan §4)
	Other  []boardCard // a thread with no stage (filter all): the Queue drawer's Other open
	// Lifted are the queued and other cards drawn in In progress for their
	// mark or item (§3.2): counted there, named on the Queue's line.
	Lifted int
	// You are the rows with an attention item, in Now's order, those with no
	// card too: the For you line, every count of it, T, the Plan's stages and
	// master's chat read it.
	You []boardCard
	// Unplaced are the records no rule of §3.2 places, "kind/word": a
	// kind added later must be placed by its PR (the step 3 test fails).
	Unplaced []string
	// PlanOf is planCardIndex of the plan: a card key → the plan tasks that
	// claim it, in plan order (board-v3-plan §6.1); the inspector names them.
	PlanOf map[string][]string
}

// forYouCount is the entries: the one count of what waits for the person, the
// header's, the For you line's, the projects page's and the calm screen's. A
// card with two asks is one card, two entries.
func (b boardModel) forYouCount() int {
	n := 0
	for _, c := range b.You {
		for _, a := range c.Attn {
			if a.entry() {
				n++
			}
		}
	}
	return n
}

func (b boardModel) count(c boardCol) int {
	n := 0
	for _, it := range b.Cols[c] {
		n += len(it.Cards)
	}
	return n
}

// boardOf places nm's rows (§3.2). all is Now's filter all: the threads
// between agents show too (§3.2, filter all).
func boardOf(nm nowModel, in nowInput, all bool) boardModel {
	b := boardModel{PlanOf: planCardIndex(in.plan)}
	var cols [boardCols][]boardCard
	for _, r := range nm.Rows { // sortNow's order: each column keeps its section's order (§3.2)
		if r.System || ((r.Hidden || r.Notice) && !all) {
			continue // the alert line's, or a thread between agents the filter hides
		}
		card, place := b.place(r, in)
		if len(card.Attn) > 0 {
			b.You = append(b.You, card)
		}
		if card.waits() {
			if place == placeQueued || place == placeOther {
				card.Queued = true
				b.Lifted++
			}
			place = card.entryPlace()
		}
		switch place {
		case placeOff, placeNone: // no stage: no card; its items are cards in master's chat (board-redesign §3.1, §4.1)
			continue
		case placeQueued:
			if len(card.Marks) > 0 { // a mark is never hidden in a fold (§3.2)
				card.Col, card.Queued = boardInProgress, true
				cols[boardInProgress] = append(cols[boardInProgress], card)
				b.Lifted++
				continue
			}
			b.Queued = append(b.Queued, card)
		case placeOther:
			b.Other = append(b.Other, card)
		default:
			card.Col = placeCol[place]
			cols[card.Col] = append(cols[card.Col], card)
		}
	}
	for c := range cols { // each in sortNow's order: priority, then age (board-plan-chat-r3 §1.1); the cards with an entry first
		slices.SortStableFunc(cols[c], func(x, y boardCard) int {
			switch {
			case x.waits() == y.waits():
				return 0
			case x.waits():
				return -1
			}
			return 1
		})
		b.Cols[c] = groupCards(boardCol(c), cols[c])
	}
	return b
}

// staged: the card has a workflow stage of its own (board-redesign §3.1).
// One with items and none has no card, the For you line names its entries.
func (c boardCard) staged() bool { return c.Stage != placeNone && c.Stage != placeOff }

// boardCauses are the record words that say why a card stands where it
// does, rather than only naming its stage (board-plan-chat-r3 §1.1): the
// group keys. A word missing here (working, accepted, review…) never groups.
var boardCauses = map[string]bool{"blocked": true, "failed": true, nowUnclosed: true, "stale": true, "body lost": true, "conflict": true}

// cardGroup is a card's group key (board-plan-chat-r3 §1.1): the first of
// its records' words that is a cause, owner-free and never parsed from its
// prose; "" when it has none, and for a card with an entry: it never folds.
func cardGroup(c boardCard) string {
	if c.waits() {
		return ""
	}
	for _, rec := range c.Row.Records {
		if boardCauses[rec.Word] {
			return rec.Word
		}
	}
	return ""
}

// boardGroupID is the key of column col's group of cause word cause.
func boardGroupID(col boardCol, cause string) string { return col.String() + ":" + cause }

// groupCards folds column col's cards of one cause word into one group,
// where its first member stands, when boardGroupMin or more share it
// (board-plan-chat-r3 §1.1); fewer stay cards in their own places.
func groupCards(col boardCol, cards []boardCard) []boardItem {
	n := map[string]int{}
	for _, c := range cards {
		if k := cardGroup(c); k != "" {
			n[k]++
		}
	}
	var out []boardItem
	at := map[string]int{}
	for _, c := range cards {
		if k := cardGroup(c); n[k] >= boardGroupMin {
			if i, ok := at[k]; ok {
				out[i].Cards = append(out[i].Cards, c)
				continue
			}
			at[k] = len(out)
			out = append(out, boardItem{Key: boardGroupID(col, k), Cause: k, Cards: []boardCard{c}})
			continue
		}
		out = append(out, boardItem{Key: c.Row.Key, Cards: []boardCard{c}})
	}
	return out
}

// place is r's card and its place: the most urgent its records give.
func (b *boardModel) place(r nowRow, in nowInput) (boardCard, boardPlace) {
	card := boardCard{Row: r, Owner: r.Owner, next: placeNone}
	best, merge, other := placeNone, false, false
	ask := false
	for _, rec := range r.Records {
		ask = ask || rec.Kind == "ask"
	}
	consider := func(p boardPlace) {
		if p < best {
			best = p
		}
		if p == placeMerge || p == placeReview {
			card.next = min(card.next, p)
		}
	}
	for _, rec := range r.Records {
		p, mark, ok := recordPlace(rec, ask)
		if !ok {
			b.Unplaced = append(b.Unplaced, rec.Kind+"/"+rec.Word)
			p = placeOther // shown, never lost: the Queue's Other open
		}
		if mark != nil {
			card.Marks = append(card.Marks, *mark)
		}
		if rec.Kind == "plan" && rec.plan == plan.Answered && p < best {
			card.Owner = "master" // master is to record the person's answer
		}
		if p == placeForYou { // an item, never the stage (§2)
			card.Attn = append(card.Attn, attnOf(rec))
			if rec.Kind == "merge" {
				merge = true
				consider(placeMerge) // a mergeable PR's stage is Merge
			} else {
				other = true
			}
			continue
		}
		consider(p)
	}
	if q := r.request; q != nil && q.waiting() && approvedHead(*q, in.merge) {
		consider(placeMerge)
	}
	card.Stage = best
	card.merge = len(card.Attn) > 0 && merge && !other
	if best == placeNone {
		return card, placeOff
	}
	return card, best
}

// recordPlace is §3.2's table, one record: its place, its health mark, and
// whether a rule knows it. ask: the row holds an open ask to the person.
func recordPlace(rec nowRecord, ask bool) (boardPlace, *boardMark, bool) {
	mark := func(note string) *boardMark { return &boardMark{Word: rec.Word, Note: note} }
	switch rec.Kind {
	case "chat": // master's reply on the card's exchange, unread in the chat (§7)
		return placeForYou, nil, true
	case "request":
		switch rec.Word {
		case "done":
			return placeDone, nil, true
		case "blocked", "failed":
			return placeBlocked, nil, true
		case "stale", "body lost":
			return placeNone, mark(rec.Note), true
		case "ask":
			return placeForYou, nil, true
		case "accepted":
			return placeInProgress, nil, true
		case "review":
			return placeReview, nil, true
		case nowUnclosed:
			return placeReview, mark("review with no gate open"), true
		case "queued":
			return placeQueued, nil, true
		}
		return placeOther, nil, true // a state no stage names, as Now's Other open
	case "board": // an untracked entry: its status word (bus/bus.go: working, idle, blocked, waiting, done)
		switch rec.Word {
		case "done":
			return placeDone, nil, true
		case "working", "idle", "waiting":
			return placeInProgress, nil, true
		case "blocked":
			return placeBlocked, nil, true
		}
		return placeOther, nil, false
	case "plan":
		return planPlace(rec, ask)
	case "ask", "draft", "promote", "base", "cleanup", "report", "foryou":
		return placeForYou, nil, true
	case "merge":
		if rec.yes != yesWith && (rec.mergeable || rec.yes == yesBack) { // dev-review §F.2: with master it asks nothing; not merged, it is back
			return placeForYou, nil, true
		}
		return placeMerge, nil, true
	case "thread":
		switch {
		case rec.Section == nowNeedsYou:
			return placeForYou, nil, true
		case rec.Word == "review":
			return placeReview, nil, true
		}
		return placeOther, nil, true
	case "gate":
		return placeReview, nil, true
	case "escalation":
		return placeBlocked, nil, true
	case "master":
		return placeOff, nil, true
	case "review": // held past nowReviewLate at an open gate
		return placeNone, mark(rec.Note), true
	case "acl":
		if rec.Section == nowNeedsYou {
			return placeForYou, nil, true
		}
		return placeBlocked, nil, true
	}
	return placeOther, nil, false
}

// planPlace is §3.2's plan table: a plan record by its task's state.
func planPlace(rec nowRecord, ask bool) (boardPlace, *boardMark, bool) {
	switch rec.plan {
	case plan.Done:
		return placeDone, nil, true
	case plan.Waiting, plan.Blocked:
		switch {
		case rec.Word == "decide": // the person's task, no ask
			return placeForYou, nil, true
		case rec.plan == plan.Blocked: // another's, a mission's block included
			return placeBlocked, nil, true
		case ask: // waits on the person's answer to its ask: in progress, the ask its item
			return placeInProgress, nil, true
		}
		return placeInProgress, &boardMark{Word: "waiting", Note: "waits for you, no question asked"}, true
	case plan.Answered, plan.InProgress:
		return placeInProgress, nil, true
	case plan.InReview:
		return placeReview, nil, true
	case plan.Upcoming:
		if rec.Word == "waits" {
			return placeQueued, nil, true
		}
		return placeOff, nil, true // next: Plan's
	case plan.Unknown:
		return placeOff, nil, true // Plan shows it, Health names the read
	}
	return placeOff, nil, false
}

// nowSettings are the settings nowInputOf reads: they only make ⚠ marks,
// never an entry (§3.4).
type nowSettings struct {
	noAccept, noReply time.Duration
	project           string // the open project: the delivery base offer is its
}

// nowInputOf is Now's input from a poll's snapshot (§3.4): the Model's
// (Model.nowInput, its feed's For you on top) and another project's counts
// (workCountsOf) are built the same way.
func nowInputOf(s snapshot, self string, now time.Time, set nowSettings) nowInput {
	w := workInput{forYou: forYou(s, nil), reqs: requestGroups(requestInputOf(s, self, now)), requests: s.requests,
		plan: s.planState, agents: s.agents, pilot: s.pilot, now: now}
	in := nowInput{workInput: w, asks: s.asks, merge: s.mergeQ, yes: s.mergeYes, ciHist: s.ciHist, personGates: s.personGates, cmds: s.cmdHistory,
		self: self, acl: s.acl, noAccept: set.noAccept, noReply: set.noReply}
	in.promote = s.promote
	if o := s.baseOffer; o != nil && set.project != "" {
		in.baseOffer = o.Text()
	}
	if d := s.planState.draft; d.has {
		if _, waiting := draftBanner(d); waiting { // the draft waits the person's typed yes (busmon-future §4.2)
			in.draft = &d.rec
		}
	}
	return in
}
