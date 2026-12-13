package main

import (
	"strings"
	"testing"
	"time"
)

// board-plan-refinements §3.2: unknown readiness is never "nothing here".
// An empty For you column, while an agent with work on the board has no
// fresh observation, says nothing is confirmed and names that agent.
func TestBoardForYouEmptyNamesTheUnobserved(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/accepted")
	st.agents["coder"] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m, _, _ := bnScreen(t, st)
	if screen := m.grid().plain(); !strings.Contains(screen, "nothing confirmed "+GlyphNone+" coder not observed") {
		t.Fatalf("coder unobserved:\n%s", screen)
	}
	// Done's cards are left out: an unobserved agent with only done work is not named.
	done := bnShared(t, "coder/done")
	done.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	if m, _, _ := bnScreen(t, done); strings.Contains(m.grid().plain(), "not observed") {
		t.Fatalf("a done card's owner named:\n%s", m.grid().plain())
	}
	st.agents["coder"].obsAt = shellNow.Add(-10 * time.Second) // a fresh observation: nothing is waiting, confirmed
	m, _, _ = bnScreen(t, st)
	if screen := m.grid().plain(); strings.Contains(screen, "not observed") {
		t.Fatalf("coder observed:\n%s", screen)
	}
}
