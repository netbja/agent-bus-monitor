package main

import (
	"strings"
	"testing"
	"time"
)

// Redesign plan §4.1: unknown is never "nothing waits". With no entry, while an
// agent with work on the board has no fresh observation, the For you line names
// that agent.
func TestBoardNoItemNamesTheUnobserved(t *testing.T) {
	pinLocal(t)
	unseen := func(st *shared, names ...string) *shared {
		for _, a := range names {
			st.agents[a] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
		}
		return st
	}
	line := func(st *shared) string { m, _ := bnScreen(t, st); return youText(m) }
	st := unseen(bnShared(t, "coder/accepted"), "coder")
	if got := line(st); got != "For you ? not known: coder" {
		t.Errorf("coder unobserved: %q", got)
	}
	if got := line(unseen(bnShared(t, "sentinel/accepted", "coder/accepted", "architect/queued"), "sentinel", "coder", "architect")); got != "For you ? not known: architect, coder, sentinel" {
		t.Errorf("three unobserved: %q", got)
	}
	// Done's cards are left out: an unobserved agent with only done work is not named.
	if got := line(unseen(bnShared(t, "coder/done"), "coder")); got != "Nothing waits for you" {
		t.Errorf("only done work: %q", got)
	}
	// Beside an entry too: the count leaves out what a terminal not seen may ask;
	// more than two agents are counted.
	with := unseen(bnShared(t, "coder/accepted"), "coder")
	with.asks = askOn("ta", "1700000000000-0")
	if got := line(with); got != "For you 1  T  ? coder  "+GlyphGate+" answer ta" {
		t.Errorf("an entry: %q", got)
	}
	many := unseen(bnShared(t, "sentinel/accepted", "coder/accepted", "architect/queued"), "sentinel", "coder", "architect")
	many.asks = askOn("ta", "1700000000000-0")
	if got := line(many); !strings.HasPrefix(got, "For you 1  T  ? 3 agents  ") {
		t.Errorf("an entry, three unobserved: %q", got)
	}
	st.agents["coder"].obsAt = shellNow.Add(-10 * time.Second) // a fresh observation: nothing is waiting, confirmed
	if got := line(st); got != "Nothing waits for you" {
		t.Errorf("coder observed: %q", got)
	}
}

// boardColText is the plain text of column c's drawn rows.
func boardColText(m Model, c boardCol) string {
	var out []string
	for _, cv := range m.boardV.cols {
		if cv.col == c {
			for _, r := range cv.rows {
				out = append(out, strings.TrimSpace(plainOf(r.line)))
			}
		}
	}
	return strings.Join(out, "\n")
}
