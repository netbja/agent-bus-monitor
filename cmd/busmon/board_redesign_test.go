package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// Redesign plan §4.1, through takeSnapshot and the view: a card with an ask
// stays in its stage's column, amber and over the older one that asks nothing,
// "◆ ask" on its second line.
func TestBoardAskCardLeadsItsColumn(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted", "coder/review", "coder/accepted", "coder/review") // ta tb tc td, each older than the last
	st.asks = append(askOn("ta", "1700000000000-0"), askOn("tb", "1700000000001-0")...)
	m, _ := bnScreen(t, st)
	for _, c := range []struct {
		col          boardCol
		asks, silent string
	}{{boardInProgress, "ta", "tc"}, {boardReview, "tb", "td"}} {
		lines := strings.Split(boardColText(m, c.col), "\n")
		if len(lines) < 4 || !strings.HasPrefix(lines[0], c.asks+" ") || !strings.HasSuffix(lines[1], GlyphGate+" ask") || !strings.HasPrefix(lines[3], c.silent+" ") {
			t.Errorf("%v: want %s with its ask, then %s:\n%s", c.col, c.asks, c.silent, strings.Join(lines, "\n"))
		}
		for _, cv := range m.boardV.cols {
			if cv.col == c.col && (cv.rows[0].barRole != RoleAttention || cv.rows[3].barRole == RoleAttention) {
				t.Errorf("%v: bars %v and %v, want the first amber alone", c.col, cv.rows[0].barRole, cv.rows[3].barRole)
			}
		}
	}
}

// The rows' own order does not matter: a card with an entry leads its column, the
// others keep theirs.
func TestAnEntryLeadsWhateverTheOrder(t *testing.T) {
	row := func(key string, recs ...nowRecord) nowRow { return nowRow{Key: key, Owner: "coder", Records: recs} }
	b := boardOf(nowModel{Rows: []nowRow{row("task:a", recReview), row("task:b", recReview), row("task:c", recReview, recAsk), row("task:d", recReview, recAsk2)}}, nowInput{}, false)
	var got []string
	for _, it := range b.Cols[boardReview] {
		got = append(got, it.Cards[0].Row.Key)
	}
	if want := []string{"task:c", "task:d", "task:a", "task:b"}; !slices.Equal(got, want) {
		t.Errorf("Review %v, want %v", got, want)
	}
}

// board-plan-chat-r3 §7.6's table, every stage: where a card with an entry is
// drawn, once, and what its second line says of a stage whose column it is not
// in. With master's chat reply alone it is where it would be without, its bar
// not amber, and it is not counted.
func TestEntryPlaceTable(t *testing.T) {
	rec := func(kind, word string) nowRecord { return nowRecord{Kind: kind, ID: "x", Word: word} }
	reply := nowRecord{Kind: "chat", ID: "9-0", Section: nowNeedsYou, Word: "reply"}
	blocked, done, queued := rec("request", "blocked"), rec("request", "done"), rec("request", "queued")
	for _, c := range []struct {
		name  string
		recs  []nowRecord
		entry string // its column with an ask
		plain string // and without
		says  string // its second line's start, "" not checked
	}{
		{"in progress", []nowRecord{recAccepted}, "In progress", "In progress", ""},
		{"review", []nowRecord{recReview}, "Review", "Review", "review"},
		{"merge", []nowRecord{recRebase}, "Merge", "Merge", "merge"},
		{"blocked", []nowRecord{blocked}, "In progress", "Blocked", "blocked"},
		{"blocked, in review", []nowRecord{recReview, blocked}, "Review", "Blocked", "blocked"},
		{"blocked, in the queue", []nowRecord{blocked, recRebase}, "Merge", "Blocked", "blocked"},
		{"blocked, in review and in the queue", []nowRecord{recReview, blocked, recRebase}, "Merge", "Blocked", "blocked"},
		{"blocked, in the queue then in review", []nowRecord{recRebase, recReview, blocked}, "Merge", "Blocked", "blocked"},
		{"queued", []nowRecord{queued}, "In progress", "queued", ""},
		{"other", []nowRecord{rec("request", "replied")}, "In progress", "other", ""},
		{"done", []nowRecord{done}, "In progress", "Done", "done"},
		{"off: a plan task that is next", []nowRecord{{Kind: "plan", ID: "x", Word: "next", plan: plan.Upcoming}}, "off", "off", ""},
		{"none", nil, "off", "off", ""},
	} {
		col, card := cardOfRow(t, append(slices.Clone(c.recs), recAsk)...)
		if col != c.entry {
			t.Errorf("%s with an ask: %s, want %s", c.name, col, c.entry)
		} else if col != "off" && (cardBarRole(card) != RoleAttention || !card.waits()) {
			t.Errorf("%s with an ask: not amber", c.name)
		}
		if txt := append(cardText(card), ""); c.says != "" && !strings.HasPrefix(txt[0], c.says) {
			t.Errorf("%s with an ask: line 2 says %q, want %s first", c.name, txt[0], c.says)
		}
		if len(c.recs) > 0 {
			if col, _ := cardOfRow(t, c.recs...); col != c.plain {
				t.Errorf("%s: %s, want %s", c.name, col, c.plain)
			}
		}
		b := boardOf(nowModel{Rows: []nowRow{{Key: "task:x", Owner: "coder", Records: append(slices.Clone(c.recs), reply)}}}, nowInput{}, false)
		if col, card := where(b, "task:x"); col != c.plain || b.forYouCount() != 0 || col != "off" && (cardBarRole(card) == RoleAttention || cardAttnMark(card) != GlyphGate+" answer") {
			t.Errorf("%s with master's reply: %s, %d entries, mark %q; want %s, none, its answer mark, not amber", c.name, col, b.forYouCount(), cardAttnMark(card), c.plain)
		}
	}
}

// A card with an entry folds into no group; the three that ask nothing do.
func TestAnEntryNeverFolds(t *testing.T) {
	st := bnShared(t, "coder/review", "coder/review", "coder/review", "coder/review") // no gate open: unclosed, one cause
	st.asks = askOn("tb", "1700000000000-0")
	m, _ := bnScreen(t, st)
	col := m.board.Cols[boardReview]
	if len(col) != 2 || col[0].group() || col[0].Cards[0].Row.Key != "task:tb" || len(col[1].Cards) != 3 {
		t.Fatalf("Review: %+v, want tb alone, then a group of three", col)
	}
	// What ⚠ shows is grouped again: the same rule.
	if col := markedOnly(m.board).Cols[boardReview]; len(col) != 2 || col[0].group() {
		t.Errorf("Review, the marked cards: %+v, want tb alone, then a group of three", col)
	}
}

// A mergeable PR's card is in Merge, its sub-line naming the step, merge and
// ready ("merge · <PR>: ready to merge, …", the merge row's own line, which
// says it: no second "merge · ready" above it); the card still in review stays
// in Review.
func TestBoardMergeableReadsMergeReady(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/review", "coder/review") // ta, tb in review; ta's PR mergeable
	st.mergeQ = bus.MergeQueueRecord{ItemsAt: shellNow.UnixMilli(), Items: []bus.MergeItem{{Head: "a" + strings.Repeat("0", 39), Title: "ta change", Subjects: []string{"ta"},
		Branch: "coder/ta", Approvers: []string{"foureyes", "reviewer-codex"}, Mergeable: true, ApprovedAt: shellNow.UnixMilli()}}}
	m, _ := bnScreen(t, st)
	got := strings.Split(boardColText(m, boardMerge), "\n")
	if len(got) < 2 || !strings.HasPrefix(got[0], "ta ") || !strings.HasPrefix(got[1], "coder "+GlyphNone+" merge "+GlyphNone+" ") || !strings.Contains(got[1], "ready") || !strings.HasSuffix(got[1], GlyphGate+" merge") {
		t.Fatalf("Merge, want ta, its sub-line merge · … ready:\n%s", strings.Join(got, "\n"))
	}
	if review := boardColText(m, boardReview); !strings.HasPrefix(review, "tb ") {
		t.Errorf("tb, still in review, is not in Review:\n%s", review)
	}
	for _, c := range []boardCol{boardInProgress, boardReview, boardBlocked} {
		if strings.Contains(boardColText(m, c), "ta") {
			t.Errorf("ta drawn in %v too", c)
		}
	}
}

// A card with two items reads its first item's word, then +1 (§3.1: one
// mark, the count of the rest).
func TestBoardCardCountsItsOtherItems(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("ta", "1700000000000-0", "1700000000001-0")
	m, _ := bnScreen(t, st)
	text := boardColText(m, boardInProgress)
	if !strings.Contains(text, GlyphGate+" ask +1") {
		t.Errorf("ta with two asks, want %q:\n%s", GlyphGate+" ask +1", text)
	}
}

// An item with no stage is no card and no task (redesign plan §4.1): the diagnosis, which reads the Board's staged cards, neither
// counts it nor calls it hidden, with a filter set or not.
func TestBoardFilterShowsFoldCardsToTheDiagnosis(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task
	m, _ := bnScreen(t, st)
	key := ""
	for _, c := range m.board.You {
		if !c.staged() {
			key = c.Row.Key
		}
	}
	if key == "" {
		t.Fatalf("no item without a stage: %+v", m.board.You)
	}
	for _, filter := range []string{"", "all"} {
		m.ui.now.filter = filter
		ts, _ := diagTasksOf(m.diagInputOf())
		for _, d := range ts {
			if d.ID == key {
				t.Errorf("filter %q: %s in the diagnosis (hidden %v): it is no Board card", filter, key, d.Hidden)
			}
		}
	}
}

// A row the Queue takes for its state (a request word no stage names, as Now's
// Other open) with an item on it is In progress's card: the Queue's Other open,
// collapsed by default, keeps only cards without an item (foureyes r1: the
// placeOther path, not only the no-stage one).
func TestBoardOtherOpenRowWithAnItemIsLifted(t *testing.T) {
	in := nowIn(shellNow)
	in.requests = []request{tracked("rp", "replied", "coder", shellNow.Add(-time.Hour))}
	b := boardFor(in, false)
	if got, _ := where(b, "task:rp"); got != "other" {
		t.Fatalf("fixture: task:rp without an item is %s, want the Queue's Other open", got)
	}
	in.asks = askOn("rp", "1700000000000-0")
	b = boardFor(in, false)
	got, card := where(b, "task:rp")
	if got != "In progress" || card.Stage != placeOther || len(card.Attn) != 1 {
		t.Errorf("task:rp with an ask: %s, stage %v, %d items; want In progress, its stage other open, 1 item", got, card.Stage, len(card.Attn))
	}
	if len(b.Other) != 0 {
		t.Errorf("%d cards in the Queue's Other open, want 0", len(b.Other))
	}
}

// An item with no stage has no card: the For you line names it by its ask's
// title, though the ask names a task the Board does not hold (redesign plan
// §4.1); it is counted once and is master's thread's pending card.
func TestBoardUnlinkedItemIsOnTheLineOnly(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.asks = askOn("nope", "1700000000000-0") // names no board task
	st.asks[0].Title = "which width?"
	m, _ := bnScreen(t, st)
	for c := range boardCols {
		if text := boardColText(m, boardCol(c)); strings.Contains(text, "which width?") || strings.Contains(text, "nope") {
			t.Errorf("the ask is on a card of %v:\n%s", boardCol(c), text)
		}
	}
	if l := youText(m); l != "For you 1  T  "+GlyphGate+" answer which width?" {
		t.Errorf("the line %q", l)
	}
	if len(m.board.Other) != 0 || len(m.board.You) != 1 {
		t.Errorf("other open %d, with an item %d: want 0 and 1", len(m.board.Other), len(m.board.You))
	}
	m = openChat(t, m, "master")
	if l := focusedCard(m); !strings.Contains(l, "pending ask · coder") {
		t.Errorf("the ask is not the pending card in master's thread: %q\n%s", l, strings.Join(paneText(m), "\n"))
	}
}

// The Plan names the column the Board draws the task's card in, a card with an
// entry included.
func TestPlanNamesTheEntrysColumn(t *testing.T) {
	for _, c := range []struct {
		state string
		ask   bool
		want  string
	}{{"blocked", false, "Blocked"}, {"blocked", true, "In progress"}, {"review", true, "Review"}, {"done", true, "In progress"}, {"done", false, "Done"}} {
		in := nowIn(shellNow)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
		in.requests = []request{tracked("x", c.state, "coder", shellNow.Add(-time.Hour))}
		if c.ask {
			in.asks = askOn("x", "1700000000000-0")
		}
		b := pmBoard(in, &p)
		drawn := ""
		for col, items := range b.Cols {
			for _, it := range items {
				if it.Cards[0].Row.Key == "task:x" {
					drawn = boardCol(col).String()
				}
			}
		}
		if got := planBoardColumn(p.rows[0], p, boardCardsOf(b)); got != c.want || drawn != c.want {
			t.Errorf("%s, an ask %v: the Plan says %q, the Board draws it in %q, want %q", c.state, c.ask, got, drawn, c.want)
		}
	}
}
