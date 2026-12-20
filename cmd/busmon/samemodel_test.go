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
	card := func(task string) string { // the card's words, whole in the detail pane (board-v3-plan §3.2: its two lines say only ⚠)
		n, key := m, ""
		for _, c := range allCards(m) {
			if strings.Contains(c.Row.Subject, task) || c.Row.Key == "task:"+task {
				key = c.Row.Key
			}
		}
		if key == "" || !n.selectCardKey(key) {
			var ks []string
			for _, c := range allCards(m) {
				ks = append(ks, c.Row.Key)
			}
			t.Fatalf("no card %s in %v", task, ks)
		}
		n = keys(t, n)
		return drawerFlat(n)
	}
	alpha, beta, gamma := card("alpha"), card("beta"), card("gamma")
	// a row blocked on a reason (gamma): the mark after it
	if !strings.Contains(gamma, "merge · CI red: build, same-model") {
		t.Errorf("gamma's row lacks the mark after its reason:\n%s", gamma)
	}
	if !strings.Contains(alpha, "same-model review") {
		t.Errorf("alpha's row lacks same-model review:\n%s", alpha)
	}
	if beta == "" || strings.Contains(beta, "same-model") {
		t.Errorf("beta's row: %q", beta)
	}
}

// claude-bp §2.3: a guardrail row's card says guardrail change; a row whose
// paths were not classified says it is treated as one; an ordinary row says
// neither. Through takeSnapshot and the view.
func TestNeedsYouMergeRowGuardrail(t *testing.T) {
	pinLocal(t)
	st := bnShared(t)
	st.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{
		{Head: "a" + strings.Repeat("0", 39), Title: "alpha change", Subjects: []string{"alpha"}, Branch: "coder/alpha", Approvers: []string{"foureyes", "reviewer-codex"},
			Mergeable: true, Classified: true, Guardrail: []string{"scripts/check.sh"}, ApprovedAt: shellNow.Add(-2 * 3600e9).UnixMilli()},
		{Head: "b" + strings.Repeat("0", 39), Title: "beta change", Subjects: []string{"beta"}, Branch: "coder/beta", Approvers: []string{"foureyes", "reviewer-codex"},
			Mergeable: true, Classified: true, ApprovedAt: shellNow.Add(-3 * 3600e9).UnixMilli()},
		{Head: "c" + strings.Repeat("0", 39), Title: "gamma change", Subjects: []string{"gamma"}, Branch: "coder/gamma", Approvers: []string{"foureyes", "reviewer-codex"},
			Mergeable: true, ApprovedAt: shellNow.Add(-4 * 3600e9).UnixMilli()}}}
	st.mergeQRead = true
	m := step(t, fixtureShell(t, 200, 45), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	card := func(task string) string {
		for _, c := range allCards(m) {
			if strings.Contains(c.Row.Subject, task) || c.Row.Key == "task:"+task {
				n := m
				if !n.selectCardKey(c.Row.Key) {
					t.Fatalf("card %s not selectable", task)
				}
				return drawerFlat(keys(t, n))
			}
		}
		t.Fatalf("no card %s", task)
		return ""
	}
	alpha, beta, gamma := card("alpha"), card("beta"), card("gamma")
	if !strings.Contains(alpha, "guardrail change") {
		t.Errorf("alpha's row lacks guardrail change:\n%s", alpha)
	}
	if !strings.Contains(gamma, "paths not classified: treated as guardrail") {
		t.Errorf("gamma's row lacks the unclassified label:\n%s", gamma)
	}
	if beta == "" || strings.Contains(beta, "guardrail") {
		t.Errorf("beta's row: %q", beta)
	}
}
