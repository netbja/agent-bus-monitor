package main

import (
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan-refinements §3.4: an item joins a card only through a field
// its writer set; else it is its own card.

func joinIn() nowInput {
	in := nowIn(shellNow)
	in.requests = []request{tracked("x", "accepted", "coder", shellNow.Add(-time.Hour))}
	return in
}

// A --needs report naming a task on the board joins that task's card (A1);
// one naming no board row is its own card.
func TestBoardReportJoinsItsTask(t *testing.T) {
	in := joinIn()
	in.forYou = []attentionItem{{Rank: rankReport, Key: "report:1-0", Agent: "master", Text: "coder waits on a worktree approval", At: shellNow, Task: "x"}}
	b := boardFor(in, false)
	if got, card := where(b, "task:x"); got != "In progress" || attnKinds(card) != "report" || card.Row.Subject != "x" || card.Owner != "coder" {
		t.Errorf("task:x: %s, items %q, subject %q, owner %q (the task's, not the report's)", got, attnKinds(card), card.Row.Subject, card.Owner)
	}
	if got, _ := where(b, "report:1-0"); got != "off" {
		t.Errorf("the report is a card of its own too: %s", got)
	}
	in.forYou[0].Task = "nope"
	if b := boardFor(in, false); whereKey(b, "report:1-0") != "off" || !youHas(b, "report:1-0") {
		t.Errorf("a report naming no board task: %s, want its own item, off the Board (master's chat, board-redesign §3.1)", whereKey(b, "report:1-0"))
	}
}

// A prompt, stuck or wait item joins the row of the task its agent holds
// (its one accepted tracked request), keeping its own agent for t and the
// excerpt; with none, or two, it is its own card.
func TestBoardWaitJoinsTheAgentsTask(t *testing.T) {
	in := joinIn()
	in.forYou = []attentionItem{{Rank: rankWait, Key: "prompt:coder:5", Agent: "coder", Text: "waits on a prompt", At: shellNow}}
	b := boardFor(in, false)
	got, card := where(b, "task:x")
	if got != "In progress" || attnKinds(card) != "foryou" || card.Stage != placeInProgress {
		t.Fatalf("task:x: %s, items %q, stage %v", got, attnKinds(card), card.Stage)
	}
	if a := cardWaitAgent(card); a != "coder" || card.Attn[0].Agent != "coder" || card.Attn[0].Jump != "t" {
		t.Errorf("wait agent %q, item %+v", a, card.Attn[0])
	}
	if got, _ := where(b, "prompt:coder:5"); got != "off" {
		t.Errorf("the prompt is a card of its own too: %s", got)
	}
	// Another agent's prompt: not on coder's task.
	in.forYou[0] = attentionItem{Rank: rankWait, Key: "prompt:sentinel:5", Agent: "sentinel", At: shellNow}
	if b := boardFor(in, false); whereKey(b, "prompt:sentinel:5") != "off" || !youHas(b, "prompt:sentinel:5") {
		t.Errorf("sentinel's prompt: %s, want its own item, off the Board", whereKey(b, "prompt:sentinel:5"))
	}
	// A request in review is not one it holds: no join.
	in = joinIn()
	in.requests[0].State = "review"
	in.forYou = []attentionItem{{Rank: rankWait, Key: "prompt:coder:5", Agent: "coder", At: shellNow}}
	if b := boardFor(in, false); whereKey(b, "prompt:coder:5") != "off" || !youHas(b, "prompt:coder:5") {
		t.Errorf("a task in review: %s, want its own item, off the Board", whereKey(b, "prompt:coder:5"))
	}
	// Two accepted requests: which one is unknown, so no join.
	in = joinIn()
	in.requests = append(in.requests, tracked("y", "accepted", "coder", shellNow.Add(-time.Hour)))
	in.forYou = []attentionItem{{Rank: rankWait, Key: "prompt:coder:5", Agent: "coder", At: shellNow}}
	if b := boardFor(in, false); whereKey(b, "prompt:coder:5") != "off" || !youHas(b, "prompt:coder:5") {
		t.Errorf("two tasks in hand: %s, want its own item, off the Board", whereKey(b, "prompt:coder:5"))
	}
}

// A3: two asks on one task and master's report on it: one card, three
// actions; answering one ask leaves the other.
func TestBoardTwoAsksOneTask(t *testing.T) {
	in := joinIn()
	in.forYou = []attentionItem{{Rank: rankReport, Key: "report:2-0", Agent: "master", Text: "coder asks twice", At: shellNow, Task: "x"}}
	in.asks = askOn("x", "1700000000000-0", "1700000000001-0")
	b := boardFor(in, false)
	if got, card := where(b, "task:x"); got != "In progress" || len(card.Attn) != 3 || b.forYouCount() != 1 || b.actions() != 3 {
		t.Fatalf("task:x: %s, items %q, %d cards %d actions", got, attnKinds(card), b.forYouCount(), b.actions())
	}
	in.asks = askOn("x", "1700000000001-0")
	if _, card := where(boardFor(in, false), "task:x"); len(card.Attn) != 2 {
		t.Errorf("one ask answered: items %q", attnKinds(card))
	}
}

// askOn are open asks from coder about task, one per id.
func askOn(task string, ids ...string) []bus.Ask {
	var out []bus.Ask
	for _, id := range ids {
		out = append(out, bus.Ask{ID: id, From: "coder", Title: "q " + id, Task: task, State: "open", Questions: []bus.AskQuestionState{{}}})
	}
	return out
}

// A --needs report and its notice to the person are one item, by key, and
// that item keeps the report's task (§3.4: the same source seen twice is
// one item); the notice, which carries no task, never drops it.
func TestForYouReportTaskSurvivesItsNotice(t *testing.T) {
	s := targetSnap() // the person is bob
	s.mergeQ.Items, s.mergeQRead = nil, false
	e := repEv(0, "coder", "coder waits on a worktree approval")
	e.To, e.Needs, e.Task = "bob", bus.NeedsAnswer, "x"
	for name, evs := range map[string][]bus.Event{
		"the report alone":        {e},
		"the report, then notice": {e, noticeEv(1, 0, "coder", "bob")},
	} {
		items, _ := itemsOf(s, evs...)
		var reps []attentionItem
		for _, it := range items {
			if it.Rank == rankReport {
				reps = append(reps, it)
			}
		}
		if len(reps) != 1 || reps[0].Task != "x" {
			t.Errorf("%s: %+v", name, reps)
		}
	}
}

// whereKey is where key's own row stands on b.
func whereKey(b boardModel, key string) string {
	got, _ := where(b, key)
	return got
}

// youHas: the board's cards with an item hold one keyed key (the chat's
// inbox reads them, board-redesign §4.1).
func youHas(b boardModel, key string) bool {
	return slices.ContainsFunc(b.You, func(c boardCard) bool { return c.Row.Key == key })
}
