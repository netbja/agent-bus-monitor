package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// review-diversity §2: busmon's Needs you merge row of a PR whose current
// approvers are all of the author's family says same-model review; another
// PR's row does not; a row blocked on a reason has it after the reason.
// Through takeSnapshot and the view.
func TestNeedsYouMergeRowSameModel(t *testing.T) {
	pinLocal(t)
	st := bnShared(t)
	st.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{
		{Head: "a" + strings.Repeat("0", 39), Title: "alpha change", Subjects: []string{"alpha"}, Branch: "coder/alpha", Approvers: []string{"foureyes", "security"},
			Mergeable: true, SameModel: true, ApprovedAt: shellNow.Add(-2 * 3600e9).UnixMilli()},
		{Head: "b" + strings.Repeat("0", 39), Title: "beta change", Subjects: []string{"beta"}, Branch: "coder/beta", Approvers: []string{"foureyes", "reviewer-codex"},
			Mergeable: true, ApprovedAt: shellNow.Add(-3 * 3600e9).UnixMilli()},
		{Head: "c" + strings.Repeat("0", 39), Title: "gamma change", Subjects: []string{"gamma"}, Branch: "coder/gamma", Approvers: []string{"foureyes", "security"},
			SameModel: true, Reasons: []string{"CI red: build"}, ApprovedAt: shellNow.Add(-4 * 3600e9).UnixMilli()}}}
	st.mergeQRead = true
	m := step(t, fixtureShell(t, 200, 45), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	screen := m.grid().plain()
	// a column's width: its rule under the headers, up to the gap
	width := 0
	for _, l := range strings.Split(screen, "\n") {
		if r := []rune(strings.TrimPrefix(l, "│")); len(r) > 0 && r[0] == '─' {
			width = strings.Index(string(r), " ") / len("─")
			break
		}
	}
	if width <= 0 {
		t.Fatalf("no column rule:\n%s", screen)
	}
	card := func(title string) string { // the card in its column (Review: merge's cards, board-redesign §3.1): its head to the next blank line
		head := GlyphGate + " merge " + title // ◆ merge: the item on the card
		out, x := "", -1
		for _, l := range strings.Split(screen, "\n") {
			r := []rune(l)
			if x < 0 {
				i := strings.Index(l, head)
				if i < 0 {
					continue
				}
				x = len([]rune(l[:i]))
			}
			text := strings.TrimSpace(strings.Trim(string(r[min(x, len(r)):min(x+width, len(r))]), "│▌ "))
			if text == "" {
				break
			}
			out += text + " " // a detail wraps onto the next row: read as one line
		}
		return out
	}
	alpha, beta := card("alpha change"), card("beta change")
	// a row blocked on a reason (gamma, in the Merge column): the mark after it
	if !strings.Contains(screen, "merge · CI red: build, same-model") {
		t.Errorf("gamma's row lacks the mark after its reason:\n%s", screen)
	}
	if !strings.Contains(alpha, "same-model review") {
		t.Errorf("alpha's row lacks same-model review:\n%s\nscreen:\n%s", alpha, screen)
	}
	if beta == "" || strings.Contains(beta, "same-model") {
		t.Errorf("beta's row: %q\nscreen:\n%s", beta, screen)
	}
}
