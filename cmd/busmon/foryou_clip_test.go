package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// For you's last card (a task's, the person's gate its item) stays reachable when the Stuck line and a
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
	// The person's gates on coder name tag-release and eight older tasks: each its task's card's item, the
	// cards in For you (board-plan-chat-r3 §6 Q1 A), which overflows, two-line cards (§1.1).
	coder := *m.snap.agents["coder"]
	coder.gates = map[string]string{"pr-122": bus.FormatGateMeta("charlie", "tag-release", "look at b1")}
	for i, task := range []string{"older-a", "older-b", "older-c", "older-d", "older-e", "older-f", "older-g", "older-h"} {
		m.snap.requests = append(m.snap.requests, inHandReq(task, "ui-grok", time.Duration(3+i)*time.Hour))
		coder.gates[fmt.Sprintf("pr-%d", 200+i)] = bus.FormatGateMeta("charlie", task, "look at "+task)
	}
	m.snap.agents["coder"] = &coder
	m.focusTab(PanelNow)
	m.refresh()
	const detail = "review · asks" // its second line (board-v3-plan §3.2): the review stage it waits in, the owner cut in a 26-cell column
	if c, ok := m.boardColOfKey("task:tag-release"); !ok || c != boardForYou {
		t.Fatalf("the fixture has no tag-release card in For you (%v %v):\n%s", c, ok, m.grid().plain())
	}
	m.selectCardKey("task:older-a")                   // For you focused, then
	m = keys(t, m, kEnd)                              // the column's last card: its bottom (the fold that started there is the Queue's, board-v3-plan §4)
	if !strings.Contains(m.grid().plain(), " more") { // "↑ n more": cards above the drawn ones
		t.Fatal("the column fits: the test needs the overflow")
	}
	for i := 0; i < 20 && !strings.Contains(m.lists.now.Selected(), "tag-release"); i++ { // from the column's bottom, up
		m = keys(t, m, tea.Key{Code: tea.KeyUp})
	}
	screen := m.grid().plain()
	lines := strings.Split(screen, "\n")
	at := -1
	for i, l := range lines {
		if strings.Contains(l, detail) && i > 0 && strings.Contains(lines[i-1], "tag-release") { // every card in For you says it: tag-release's
			at = i
		}
	}
	// The whole card is drawn: its two lines (board-plan-chat-r3 §1.1) between
	// the selected frame's borders on its spacers (dev-review §A.1 rule 2),
	// inside the panel's frame (its bottom border after them).
	if at < 2 || at+1 >= len(lines) || !strings.Contains(lines[at-1], "tag-release") || !strings.Contains(lines[at-2], glyphTopLeft) || !strings.Contains(lines[at+1], glyphBottomLeft) || !strings.Contains(strings.Join(lines[at+2:], "\n"), "╰") {
		t.Errorf("selected %q, the card not drawn whole inside the frame:\n%s", m.lists.now.Selected(), screen)
	}
}
