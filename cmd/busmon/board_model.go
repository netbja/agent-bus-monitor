package main

import (
	"cmp"
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Board's model (busmon-kanban §3, board-redesign §3.1): Now's rows
// (nowOf) placed in three columns from their records, never from their
// section or their words. A row goes to its stage's column, the first whose
// rule holds in placement precedence Blocked > Merge > Review > In progress;
// Merge is drawn in Review. What a card asks of the person (its attention
// items) never moves it: it marks its head ◆, and a row with items and no
// stage is no card (board-redesign §3.1: the chat holds it). Health records
// place nothing: they mark the card (§3.2).

// boardCol is a column, in drawing order (§3.1).
type boardCol int

const (
	boardInProgress boardCol = iota
	boardReview              // Merge's cards too, merge-ready first (board-redesign §3.1)
	boardBlocked
	boardDone // drawn with d only
	boardCols
)

func (c boardCol) String() string {
	return [...]string{"In progress", "Review", "Blocked", "Done"}[c]
}

// boardPlace is what a record says of its row's place, in placement
// precedence: the lower wins.
type boardPlace int

const (
	placeForYou boardPlace = iota
	placeBlocked
	placeMerge
	placeReview
	placeInProgress
	placeQueued // In progress's fold, "› N queued"
	placeOther  // In progress's second fold, "› N other open": a thread with no stage
	placeDone
	placeOff  // not on the board: Plan's rows, the alert line's
	placeNone // places nothing: a health mark
)

var placeCol = map[boardPlace]boardCol{placeBlocked: boardBlocked, placeMerge: boardReview,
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
}

// boardItem is a column's entry: one card, or a group of two or more with
// the same owner and cause (§3.3).
type boardItem struct {
	Key   string // the card's row key, or the group's attentionGroup key
	Cause string // a group's: the phrase up to its first ":"
	Cards []boardCard
}

// group says the item is a group card.
func (it boardItem) group() bool { return len(it.Cards) > 1 }

// boardModel is the board: its columns, and In progress's two folds.
type boardModel struct {
	Cols   [boardCols][]boardItem
	Queued []boardCard // requested, or a plan task waiting on another: "› N queued"
	Other  []boardCard // a thread with no stage (filter all): "› N other open"
	// You are the cards with an attention item, in Now's order: in their
	// columns, or on no column when they have no stage. Not drawn as a
	// column: the header's count, T and the Plan's count read it (§4.2).
	You []boardCard
	// Unplaced are the records no rule of §3.2 places, "kind/word": a
	// kind added later must be placed by its PR (the step 3 test fails).
	Unplaced []string
}

// forYouCount is the cards with an item: the one "waits for you" every
// reader shows (§3.4).
func (b boardModel) forYouCount() int { return len(b.You) }

// actions are the items of the Board's cards: a card with two asks is one
// card, two actions (board-plan-refinements §2).
func (b boardModel) actions() int {
	n := 0
	for _, c := range b.You {
		n += len(c.Attn)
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

// strip is the header's strip from the cards with an item: the merges the
// person's m may do, the rest to decide; decide + merge is their count.
func (b boardModel) strip(unread int) queueStrip {
	q := queueStrip{unread: unread}
	for _, c := range b.You {
		if c.merge {
			q.merge++
		} else {
			q.decide++
		}
	}
	return q
}

// boardOf places nm's rows (§3.2). all is Now's filter all: the threads
// between agents show too (§3.2, filter all).
func boardOf(nm nowModel, in nowInput, all bool) boardModel {
	var b boardModel
	var cols [boardCols][]boardCard
	for _, r := range nm.Rows { // sortNow's order: each column keeps its section's order (§3.2)
		if r.System || ((r.Hidden || r.Notice) && !all) {
			continue // the alert line's, or a thread between agents the filter hides
		}
		card, place := b.place(r, in)
		if len(card.Attn) > 0 {
			b.You = append(b.You, card)
		}
		switch place {
		case placeOff, placeNone: // no stage: no card (board-redesign §3.1)...
			if len(card.Attn) == 0 {
				continue
			}
			// ...but its items stay on it until step 4 takes them off (master's chat draws them since step 3): a ◆ card in
			// In progress itself (master's option B, board-redesign §8), never in the "other open"
			// fold, closed by default, where a prompt the person must answer would hide.
			card.Col = boardInProgress
			cols[boardInProgress] = append(cols[boardInProgress], card)
		case placeQueued:
			if len(card.Marks) > 0 || len(card.Attn) > 0 { // a mark or an item is never hidden in a fold (§3.2)
				card.Col, card.Queued = boardInProgress, true
				cols[boardInProgress] = append(cols[boardInProgress], card)
				continue
			}
			b.Queued = append(b.Queued, card)
		case placeOther:
			if len(card.Attn) > 0 { // an item is never hidden in a fold (§3.2)
				card.Col = boardInProgress
				cols[boardInProgress] = append(cols[boardInProgress], card)
				continue
			}
			b.Other = append(b.Other, card)
		default:
			card.Col = placeCol[place]
			cols[card.Col] = append(cols[card.Col], card)
		}
	}
	// Review: merge-ready first, then as sortNow ordered them (board-redesign §3.1).
	slices.SortStableFunc(cols[boardReview], func(x, y boardCard) int {
		return cmp.Compare(boolRank(!cardMergeReady(x)), boolRank(!cardMergeReady(y)))
	})
	for c := range cols {
		b.Cols[c] = groupCards(cols[c])
	}
	for i := range b.You { // the column its card was drawn in
		b.You[i].Col = youCol(b, b.You[i].Row.Key, b.You[i].Col)
	}
	return b
}

// youCol is the column key's card is drawn in, else col.
func youCol(b boardModel, key string, col boardCol) boardCol {
	for c := range b.Cols {
		for _, it := range b.Cols[c] {
			for _, cd := range it.Cards {
				if cd.Row.Key == key {
					return boardCol(c)
				}
			}
		}
	}
	return col
}

// boolRank orders false before true.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cardMergeReady: the card's PR is in Merge and the person's m may merge it.
func cardMergeReady(c boardCard) bool {
	if c.Stage != placeMerge {
		return false
	}
	for _, rec := range c.Row.Records {
		if rec.Kind == "merge" && rec.mergeable {
			return true
		}
	}
	return false
}

// staged: the card has a workflow stage of its own (board-redesign §3.1).
// One with items and none is drawn in In progress, outside its folds, until
// step 4 of board-redesign §8 takes it off the Board (master's option B);
// master's chat draws its items since step 3.
func (c boardCard) staged() bool { return c.Stage != placeNone && c.Stage != placeOff }

// cardGroup is a card's group key (§3.3): its owner and cause, "" when it
// folds with nothing.
func cardGroup(c boardCard) string {
	if cause := nowCause(c.Row); bus.ValidName(c.Owner) && cause != "" {
		return attentionGroup(c.Owner, cause)
	}
	return ""
}

// groupCards folds a column's cards of one owner and cause into one group
// card, where its first member stands; a group needs two (§3.3).
func groupCards(cards []boardCard) []boardItem {
	var out []boardItem
	at := map[string]int{}
	for _, c := range cards {
		if k := cardGroup(c); k != "" {
			if i, ok := at[k]; ok {
				out[i].Cards = append(out[i].Cards, c)
				continue
			}
			at[k] = len(out)
		}
		out = append(out, boardItem{Key: c.Row.Key, Cards: []boardCard{c}})
	}
	for i := range out {
		if out[i].group() {
			out[i].Key, out[i].Cause = cardGroup(out[i].Cards[0]), nowCause(out[i].Cards[0].Row)
		}
	}
	return out
}

// place is r's card and its place: the most urgent its records give.
func (b *boardModel) place(r nowRow, in nowInput) (boardCard, boardPlace) {
	card := boardCard{Row: r, Owner: r.Owner}
	best, merge, other := placeNone, false, false
	ask := false
	for _, rec := range r.Records {
		ask = ask || rec.Kind == "ask"
	}
	consider := func(p boardPlace) {
		if p < best {
			best = p
		}
	}
	for _, rec := range r.Records {
		p, mark, ok := recordPlace(rec, ask)
		if !ok {
			b.Unplaced = append(b.Unplaced, rec.Kind+"/"+rec.Word)
			p = placeOther // shown, never lost: In progress's other open fold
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
	case "ask", "draft", "promote", "base", "report", "foryou":
		return placeForYou, nil, true
	case "merge":
		if rec.mergeable {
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
// never a For you card (§3.4).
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
	in := nowInput{workInput: w, asks: s.asks, merge: s.mergeQ, personGates: s.personGates, cmds: s.cmdHistory,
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
