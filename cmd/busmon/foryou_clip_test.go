package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The For you column's last card stays reachable when the Stuck line and a
// wait card's terminal lines fill an 80x25 Board (reviewer-codex on
// foryou-inputs, dnjrwepza166): selecting it scrolls the column until its
// detail line ("review · asks your review") is drawn inside the frame.
func TestForYouLastCardDetailReachable(t *testing.T) {
	pinLocal(t)
	pinAlert(t, 80)
	pinUrgent(t, 90)
	m := fixtureShell(t, 80, 25)
	m.snap.requests = append(m.snap.requests, inHandReq("tag-release", "release", 30*time.Minute))
	c2 := *m.snap.agents["release"]
	c2.message = "fixing the review"
	m.snap.agents["coder2"] = &c2
	inReview := inHandReq("park-cmd", "coder2", 2*time.Hour)
	inReview.State, inReview.Updated = "review", shellNow.Add(-25*time.Minute)
	m.snap.requests = append(m.snap.requests, inReview)
	m.focusTab(PanelNow)
	m.refresh()
	const detail = "review · asks your review"
	if !strings.Contains(m.grid().plain(), "look at b1") {
		t.Fatalf("the fixture has no look at b1 card:\n%s", m.grid().plain())
	}
	if strings.Contains(m.grid().plain(), detail) {
		t.Fatal("the column fits: the test needs the overflow")
	}
	for i := 0; i < 8 && !strings.Contains(m.lists.now.Selected(), "pr-122"); i++ {
		m = keys(t, m, tea.Key{Code: tea.KeyDown})
	}
	screen := m.grid().plain()
	lines := strings.Split(screen, "\n")
	at := -1
	for i, l := range lines {
		if strings.Contains(l, detail) {
			at = i
		}
	}
	// The whole card is drawn: its head above the detail, its keys under it,
	// all inside the frame (the frame's bottom border after them).
	if at < 1 || at+2 >= len(lines) || !strings.Contains(lines[at-1], "look at b1") || !strings.Contains(lines[at+1], "c chat · enter open") || !strings.Contains(strings.Join(lines[at+2:], "\n"), "╰") {
		t.Errorf("selected %q, the card not drawn whole inside the frame:\n%s", m.lists.now.Selected(), screen)
	}
}
