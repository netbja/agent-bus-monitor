package main

import (
	"strings"
	"testing"
)

// board-plan-refinements §2 (PR B): one task, one workflow stage, zero or
// more attention items. A card with items is For you's, whatever its stage
// (board-plan-chat-r3 §6 Q1 A); without, in its stage's column, off the
// Board with no stage.

// cardOfRow is the one card boardOf makes of a row with recs.
func cardOfRow(t *testing.T, recs ...nowRecord) (string, boardCard) {
	t.Helper()
	b := boardOf(nowModel{Rows: []nowRow{{Key: "task:x", Owner: "coder", Records: recs}}}, nowInput{}, false)
	if col, card := where(b, "task:x"); col != "off" {
		return col, card
	}
	return "off", boardCard{}
}

func attnKinds(c boardCard) string {
	var k []string
	for _, it := range c.Attn {
		k = append(k, it.Kind)
	}
	return strings.Join(k, ",")
}

var (
	recReview    = nowRecord{Kind: "request", ID: "x", Word: "review"}
	recAccepted  = nowRecord{Kind: "request", ID: "x", Word: "accepted"}
	recAsk       = nowRecord{Kind: "ask", ID: "1700000000000-0", Section: nowNeedsYou, Word: "ask", From: "coder"}
	recAsk2      = nowRecord{Kind: "ask", ID: "1700000000001-0", Section: nowNeedsYou, Word: "ask", From: "coder"}
	recMergeable = nowRecord{Kind: "merge", ID: "a" + strings.Repeat("0", 39), Section: nowNeedsYou, Word: "merge", mergeable: true}
	recRebase    = nowRecord{Kind: "merge", ID: "b" + strings.Repeat("0", 39), Section: nowNeedsYou, Word: "merge", Note: "rebase pending"}
)

// One fixture per record kind: its stage and its items.
func TestBoardStageAndItemsPerKind(t *testing.T) {
	for _, c := range []struct {
		name  string
		rec   nowRecord
		stage boardPlace
		items string
	}{
		{"request accepted", recAccepted, placeInProgress, ""},
		{"request review", recReview, placeReview, ""},
		{"request blocked", nowRecord{Kind: "request", Word: "blocked"}, placeBlocked, ""},
		{"request ask", nowRecord{Kind: "request", ID: "x", Word: "ask"}, placeNone, "request"},
		{"board working", nowRecord{Kind: "board", Word: "working"}, placeInProgress, ""},
		{"gate", nowRecord{Kind: "gate", ID: "r1", Word: "review"}, placeReview, ""},
		{"escalation", nowRecord{Kind: "escalation", ID: "e1", Word: "escalated"}, placeBlocked, ""},
		{"ask", recAsk, placeNone, "ask"},
		{"report needs", nowRecord{Kind: "report", ID: "report:1-0", Section: nowNeedsYou, Word: "needs", From: "coder"}, placeNone, "report"},
		{"wait", nowRecord{Kind: "foryou", ID: "wait:coder:1", Section: nowNeedsYou, Word: "wait", From: "coder"}, placeNone, "foryou"},
		{"thread to the person", nowRecord{Kind: "thread", ID: "t1", Section: nowNeedsYou, Word: "directive"}, placeNone, "thread"},
		{"draft", nowRecord{Kind: "draft", ID: "d", Section: nowNeedsYou, Word: "draft"}, placeNone, "draft"},
		{"mergeable merge", recMergeable, placeMerge, "merge"},
		{"rebase-pending merge", recRebase, placeMerge, ""},
	} {
		col, card := cardOfRow(t, c.rec)
		if card.Stage != c.stage || attnKinds(card) != c.items {
			t.Errorf("%s: stage %v items %q, want %v %q", c.name, card.Stage, attnKinds(card), c.stage, c.items)
		}
		want := map[boardPlace]string{placeNone: "off",
			placeInProgress: "In progress", placeReview: "Review", placeMerge: "Merge",
			placeBlocked: "Blocked"}[c.stage]
		if c.items != "" { // the person's next action (board-plan-chat-r3 §6 Q1 A)
			want = "For you"
		}
		if col != want {
			t.Errorf("%s: column %s with items %q, want %s", c.name, col, c.items, want)
		}
	}
}

// An ask on a task in review: in For you, its stage kept and its sub-line
// naming it; once the ask is answered (gone from the sources), the next
// build puts it back in Review, the item gone.
func TestBoardAskOverlaysTheStage(t *testing.T) {
	col, card := cardOfRow(t, recReview, recAsk)
	if col != "For you" || card.Stage != placeReview || attnKinds(card) != "ask" {
		t.Fatalf("with the ask: %s, stage %v, items %q", col, card.Stage, attnKinds(card))
	}
	if txt := cardText(card); len(txt) == 0 || !strings.HasPrefix(txt[0], "review") {
		t.Errorf("sub-line: %q, want the stage first", txt)
	}
	if col, card := cardOfRow(t, recReview); col != "Review" || len(card.Attn) != 0 {
		t.Errorf("answered: %s, items %q", col, attnKinds(card))
	}
	// A4: the PR moved to the merge queue while the ask stood.
	if col, card := cardOfRow(t, recReview, recRebase, recAsk); col != "For you" || card.Stage != placeMerge {
		t.Errorf("queued with the ask: %s, stage %v", col, card.Stage)
	} else if txt := cardText(card); !strings.HasPrefix(txt[0], "merge "+GlyphNone+" rebase pending") {
		t.Errorf("merge sub-line: %q", txt)
	}
	// Who it waits on in review: the reviewers holding an open gate.
	b0 := boardOf(nowModel{Rows: []nowRow{{Key: "task:x", Owner: "coder", Review: &nowReview{Waits: []string{"reviewer-codex"}}, Records: []nowRecord{recReview, recAsk}}}}, nowInput{}, false)
	if _, card := where(b0, "task:x"); cardStage(card) != "review "+GlyphNone+" reviewer-codex" {
		t.Errorf("review sub-line: %q", cardStage(card))
	}
	// The state line already naming the stage: no second line saying it.
	b := boardOf(nowModel{Rows: []nowRow{{Key: "task:x", Owner: "coder", State: "merge", Records: []nowRecord{recMergeable}}}}, nowInput{}, false)
	if _, card := where(b, "task:x"); cardStage(card) != "" {
		t.Errorf("merge said twice: %q", cardStage(card))
	}
	if col, _ := cardOfRow(t, recReview, recRebase); col != "Merge" {
		t.Errorf("queued, ask answered: %s, want Merge", col)
	}
}

// Cards and actions apart: a card with two asks is one card, two actions;
// two asks on one task are never merged (A3).
func TestBoardCardsAndActions(t *testing.T) {
	b := boardOf(nowModel{Rows: []nowRow{
		{Key: "task:x", Owner: "coder", Records: []nowRecord{recReview, recAsk, recAsk2}},
		{Key: "task:y", Owner: "coder2", Records: []nowRecord{recAccepted}},
	}}, nowInput{}, false)
	if b.forYouCount() != 1 || b.actions() != 2 {
		t.Fatalf("For you %d cards, %d actions; want 1, 2", b.forYouCount(), b.actions())
	}
	if got := boardLabel(b.forYouCount()+1, b.actions(), 0); got != "2 cards "+GlyphNone+" 2 actions" {
		t.Errorf("label %q", got)
	}
	if got := boardLabel(3, 0, 0); got != "3 cards" {
		t.Errorf("no action: %q", got)
	}
}

// reviewer-codex r1, foureyes r2 (master: option a): the label stays whole
// beside the title, long when it fits, short when room is short, so the tab's
// unread note and the strip's window stay too.
func TestBoardLabelWholeBesideTheTitle(t *testing.T) {
	pinLocal(t)
	long := "7 cards " + GlyphNone + " 3 actions " + GlyphNone + " 1 " + GlyphWarn // the columns' cards, For you's three included (board-plan-chat-r3 §6 Q1 A), the folds' count apart
	short := "7 " + GlyphNone + " 3 act " + GlyphNone + " 1 " + GlyphWarn
	for _, c := range []struct {
		w, h        int
		label, note string
		strip       bool // the strip's window is whole
	}{
		{60, 24, short, "", false},                                   // the narrow tier: no tabs; the window, 40 cells, is cut with an ellipsis: the headers under it name its columns
		{80, 30, short, "", true},                                    // the tabs are short names already at 80
		{100, 30, short, "3 Activity ", true},                        // For you is before the window: the strip takes the note's room
		{120, 40, short, "3 Activity " + GlyphNone + " 7 new", true}, // the strip takes the room; three columns beside the detail pane from 103, all five from 160, Merge empty
		{160, 45, long, "3 Activity " + GlyphNone + " 7 new", false},
	} {
		m, _ := boardShell(t, c.w, c.h, nil)
		top := m.grid().rowText(m.layout.Lower.Y)
		if !strings.Contains(top, " "+c.label+" ") {
			t.Errorf("%dx%d: the frame's top %q lacks %q", c.w, c.h, top, c.label)
		}
		if c.w == 60 && !strings.Contains(top, GlyphChoiceL+" In progress 1") {
			t.Errorf("60 cols: no strip: %q", top)
		}
		if c.label == short && strings.Contains(top, long) {
			t.Errorf("%dx%d: both labels: %q", c.w, c.h, top)
		}
		if !strings.Contains(top, c.note) {
			t.Errorf("%dx%d: the tab's note %q is gone: %q", c.w, c.h, c.note, top)
		}
		if has := strings.Contains(top, GlyphChoiceL+" ") && strings.Contains(top, " "+GlyphChoiceR); has != c.strip {
			t.Errorf("%dx%d: the strip's window %v, want %v: %q", c.w, c.h, has, c.strip, top)
		}
	}
	if got := boardLabelShort(3, 0, 0); got != "3 cards" {
		t.Errorf("short, nothing to act on: %q, want the long words", got)
	}
}

// board-plan-chat-r3 §5 "PR 3", a card drawn once: its second line never
// repeats its title (a merge row's phrase leads with the PR title, which is
// the task's name here).
func TestBoardCardLineDropsItsTitle(t *testing.T) {
	c := boardCard{Col: boardForYou, Stage: placeMerge, Owner: "coder",
		Row: nowRow{Key: "task:fix-x", Subject: "fix-x", State: "merge", Phrase: "fix-x: ready to merge, 2 approvals"}}
	txt := cardText(c)
	if len(txt) == 0 || strings.Contains(strings.Join(txt, "\n"), "fix-x") || !strings.Contains(txt[len(txt)-1], "ready to merge") {
		t.Errorf("second line %q: want the state and its detail, not the title", txt)
	}
	c.Row.Phrase = "another-pr: ready to merge"
	if txt := cardText(c); !strings.Contains(strings.Join(txt, "\n"), "another-pr: ready") {
		t.Errorf("a PR title other than the card's is kept: %q", txt)
	}
}
