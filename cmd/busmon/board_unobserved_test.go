package main

import (
	"strings"
	"testing"
	"time"
)

// board-plan-refinements §3.2: unknown readiness is never "nothing for you".
// With no item on the Board (the For you column gone, board-redesign §3.1),
// while an agent with work on the board has no fresh observation, In progress
// says nothing is confirmed and names that agent (master: keep it visible).
func TestBoardNoItemNamesTheUnobserved(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.agents["coder"] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m, _, _ := bnScreen(t, st)
	if len(m.board.You) != 0 {
		t.Fatalf("fixture: %d cards with items", len(m.board.You))
	}
	if col := boardColText(m, boardInProgress); !strings.Contains(col, "nothing confirmed "+GlyphNone+" coder not observed") {
		t.Fatalf("coder unobserved, In progress:\n%s", col)
	}
	// Five unobserved agents, wider than the column: the line wraps, never cut ("not …").
	many := bnShared(t, "architect/accepted", "coder/accepted", "foureyes/accepted", "reviewer-codex/accepted", "sentinel/accepted")
	for _, a := range []string{"architect", "coder", "foureyes", "reviewer-codex", "sentinel"} {
		many.agents[a] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	}
	m, _, _ = bnScreen(t, many)
	if col := strings.Join(strings.Fields(boardColText(m, boardInProgress)), " "); !strings.Contains(col, "nothing confirmed "+GlyphNone+" architect, coder, foureyes, reviewer-codex, sentinel not observed") {
		t.Fatalf("five unobserved, In progress:\n%s", boardColText(m, boardInProgress))
	}
	// Done's cards are left out: an unobserved agent with only done work is not named.
	done := bnShared(t, "coder/done")
	done.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	if m, _, _ := bnScreen(t, done); strings.Contains(m.grid().plain(), "not observed") {
		t.Fatalf("a done card's owner named:\n%s", m.grid().plain())
	}
	// An item on the Board: something does wait for the person, no line.
	withItem := bnShared(t, "coder/accepted")
	withItem.agents["coder"] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	withItem.asks = askOn("ta", "1700000000000-0")
	if m, _, _ := bnScreen(t, withItem); len(m.board.You) == 0 || strings.Contains(m.grid().plain(), "not observed") {
		t.Fatalf("an item on the Board (%d cards with items), the line drawn anyway:\n%s", len(m.board.You), m.grid().plain())
	}
	st.agents["coder"].obsAt = shellNow.Add(-10 * time.Second) // a fresh observation: nothing is waiting, confirmed
	m, _, _ = bnScreen(t, st)
	if strings.Contains(m.grid().plain(), "not observed") {
		t.Fatalf("coder observed:\n%s", m.grid().plain())
	}
}

// boardColText is the plain text of column c's drawn rows.
func boardColText(m Model, c boardCol) string {
	var out []string
	for _, cv := range m.boardV.cols {
		if cv.col == c {
			for _, r := range cv.rows {
				if r.edge != edgeNone { // a card's border is no text (board-v3-plan §3.2)
					continue
				}
				out = append(out, strings.TrimSpace(plainOf(r.line)))
			}
		}
	}
	return strings.Join(out, "\n")
}
