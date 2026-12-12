package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-future §13 step 2: For you removed (§4.3), with the person's
// answers to Q2 (c everywhere, Plan's fold-all on space) and Q3 (w on a
// Needs attention row: the chat with a nudge prefilled).

// No For you frame at any tier; wide and medium give Agents the width and
// the lower tab the rest; narrow's 4 is Agents and there is no 5.
func TestForYouGone(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{160, 45}, {120, 40}, {70, 30}} {
		m := nowShell(t, size[0], size[1])
		l := m.layout
		if l.ForYou.H != 0 || slicesContains(l.Visible, PanelForYou) || m.ui.focus == PanelForYou {
			t.Errorf("%v: For you is laid out: %+v, visible %v, focus %v", size, l.ForYou, l.Visible, m.ui.focus)
		}
		if strings.Contains(m.grid().plain(), glyphHorizontal+" For you") { // the Board's column header is no frame
			t.Errorf("%v: a For you frame on screen:\n%s", size, m.grid().plain())
		}
		if l.Tier != TierNarrow && (l.Agents.X != 0 || l.Agents.W != size[0]) {
			t.Errorf("%v: Agents does not take the width: %+v", size, l.Agents)
		}
	}
	m := nowShell(t, 70, 30)
	if m.layout.Tier != TierNarrow {
		t.Fatalf("70x30 is %v", m.layout.Tier)
	}
	if m = keys(t, m, '4'); m.layout.Active != PanelAgents {
		t.Fatalf("narrow 4: %v, want Agents", m.layout.Active)
	}
	if m = keys(t, m, '5'); m.layout.Active != PanelAgents {
		t.Fatalf("narrow 5 moved to %v: there is no fifth view", m.layout.Active)
	}
	if slicesContains(narrowPanels, PanelForYou) {
		t.Fatalf("narrowPanels still holds For you: %v", narrowPanels)
	}
}

func slicesContains(ps []PanelID, p PanelID) bool {
	for _, x := range ps {
		if x == p {
			return true
		}
	}
	return false
}

// §4.3's migration table, walked: every rank For you had is in the fixture,
// and each item is somewhere else now: a Needs you row, the alert line, or
// an unread mark. The pause and the delivery base offer, For you's own
// rows, are the alert line and a Needs you row.
func TestForYouMigration(t *testing.T) {
	pinLocal(t)
	snap := futureSnap(shellNow) // nowSnap's items and the stall guard's two
	head := strings.Repeat("f", 40)
	snap.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 8, Head: head, Branch: "coder/x", Title: "x", Mergeable: true}}}
	snap.mergeQRead = true
	snap.baseOffer = &baseoffer.Offer{Project: "agent-bus-monitor", Base: "main", Source: "default", Ahead: []baseoffer.Ahead{{Branch: "dev", Count: 3}}}
	at := func(ms int64) string {
		return fmt.Sprintf("%d-0", shellNow.Add(-time.Duration(ms)*time.Millisecond).UnixMilli())
	}
	m := step(t, fixtureShell(t, 160, 45), pollMsg{snap: snap, at: shellNow})
	m.cfg.getenv = func(string) string { return "" } // the person's own shell
	m.cfg.ancestor = func(context.Context) (string, error) { return "", nil }
	m = step(t, m, tailMsg{events: []bus.Event{
		{Kind: "report", ID: at(7000), Agent: "docs", RKind: "note", To: nowSelf, Needs: bus.NeedsAnswer, Message: "Which order for the notes?"},
		{Kind: "cmd", ID: at(6000), Type: bus.CmdReply, From: "coder", Target: nowSelf, Message: "done, see the PR"},
	}})
	seen := map[int]bool{}
	alerts := ""
	for _, a := range m.alerts() {
		alerts += a.text() + "\n"
	}
	for _, it := range m.forYou {
		seen[it.Rank] = true
		switch it.Rank {
		case rankHealth:
			if !strings.Contains(alerts, Preview(nowFirstLine(it.Text))) {
				t.Errorf("health %s: not on the alert line:\n%s", it.Key, alerts)
			}
		case rankMerge:
			if it.Key != mergeUnknownKey {
				if !slicesRow(m.nowM, func(r nowRow) bool { return nowJoins(r, it.Key) && r.Section == nowNeedsYou }) {
					t.Errorf("merge %s: no Needs you row", it.Key)
				}
			} else if !strings.Contains(alerts, Preview(nowFirstLine(it.Text))) { // the queue unread: an alert, no task's
				t.Errorf("health %s: not on the alert line:\n%s", it.Key, alerts)
			}
		case rankUnread:
			id, _ := lineKeyID(it.Key)
			if !unreadLine(m, id) {
				t.Errorf("unread %s: no unread mark in Activity", it.Key)
			}
		default:
			found := false
			for _, r := range m.nowM.Rows {
				hit := r.Key == it.Key || nowJoins(r, it.Key)
				for _, rec := range r.Records {
					hit = hit || (it.AskID != "" && rec.Kind == "ask" && rec.ID == it.AskID)
				}
				if hit && r.Section == nowNeedsYou {
					found = true
				}
			}
			if !found {
				t.Errorf("rank %d %s: no Needs you row", it.Rank, it.Key)
			}
		}
	}
	for _, rank := range []int{rankAsk, rankHealth, rankWait, rankGate, rankReport, rankMerge, rankUnread} {
		if !seen[rank] {
			t.Errorf("the fixture has no item of rank %d: the table is not walked", rank)
		}
	}
	if !strings.Contains(alerts, "PAUSED") {
		t.Errorf("the pause is not on the alert line:\n%s", alerts)
	}
	if r := nowRowOf(t, m.nowM, nowBaseKey); r.Section != nowNeedsYou || !strings.Contains(r.Phrase, "delivery base") {
		t.Errorf("the base offer row: %v %q", r.Section, r.Phrase)
	}
	m = keys(t, m, '1')
	m.selectCardKey(nowBaseKey)
	if m = keys(t, m, kEnter, 'v'); m.ui.base == nil { // the drawer, then v its page (enter on an open drawer closes it, busmon-future-1b)
		t.Errorf("enter on the base offer row opened no dialog")
	}
}

// For you's medium cap and its "+N more" are gone; Now never says it.
func TestNoMoreLine(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{120, 40}, {120, 30}, {80, 24}} {
		m := nowShell(t, size[0], size[1])
		if plain := m.grid().plain(); strings.Contains(plain, " more") && strings.Contains(plain, "+") && strings.Contains(plain, "more\n") {
			t.Errorf("%v: a \"+N more\" line:\n%s", size, plain)
		}
		for _, p := range shellPanels {
			for _, it := range m.lists.of(p).items {
				if it.Key == "more" {
					t.Errorf("%v: panel %v holds a more row", size, p)
				}
			}
		}
	}
}

// Q2: c opens the chat on every tab, Plan included; Plan's fold-all is
// space on a group title (enter still folds the one group).
func TestChatEverywhereAndPlanFoldAll(t *testing.T) {
	pinLocal(t)
	m := keys(t, planShellOf(t, shortPlan(), 160, 40), '2')
	m = press(t, m, 'c')
	if m.ui.compose == nil || m.ui.compose.to.value() != "@master" {
		t.Fatalf("c on Plan: %+v", m.ui.compose)
	}
	m = keys(t, planShellOf(t, shortPlan(), 160, 40), '2')
	groups := planTabGroupsOf(m.snap.planState, planTabIndexOf(m.snap.planState))
	if len(groups) < 2 {
		t.Fatalf("the fixture has %d groups", len(groups))
	}
	m.lists.plan.Select(planTabGroupKey + groups[0].id)
	m = press(t, m, ' ')
	for _, g := range groups {
		if !m.ui.plan.folded(g) {
			t.Fatalf("space on a group title: %q stays open", g.id)
		}
	}
	m = press(t, m, ' ')
	for _, g := range groups {
		if m.ui.plan.folded(g) {
			t.Fatalf("space again: %q stays folded", g.id)
		}
	}
	for _, it := range m.lists.plan.items { // a task row: space folds nothing
		if it.Selectable && !strings.HasPrefix(it.Key, planTabGroupKey) {
			m.lists.plan.Select(it.Key)
			break
		}
	}
	m = press(t, m, ' ')
	for _, g := range groups {
		if m.ui.plan.folded(g) {
			t.Fatalf("space on a task folded %q", g.id)
		}
	}
}

// Q3: w on a Needs attention row opens the chat to its owner, the nudge
// prefilled, nothing sent; on another row w is as before.
func TestWNudgesOnAttentionRow(t *testing.T) {
	pinLocal(t)
	m := keys(t, nowShell(t, 160, 45), '1')
	m.selectCardKey("task:quota-fix")
	r, _ := m.nowRowByKey("task:quota-fix")
	if r.Section != nowAttention {
		t.Fatalf("the fixture's quota-fix is %v", r.Section)
	}
	w := &fakeWriter{}
	m = keys(t, step(t, shellWith(t, 160, 45, shellConfig{w: w}, false), pollMsg{snap: nowSnap(shellNow), at: shellNow}), '1')
	m.selectCardKey("task:quota-fix")
	before := len(w.sent)
	m = press(t, m, 'w')
	c := m.ui.compose
	if c == nil || c.to.value() != "@qa" || !strings.HasPrefix(c.area.value(), "nudge: ") || !strings.Contains(c.area.value(), "out of quota") {
		t.Fatalf("w on the attention row: %+v", c)
	}
	if len(w.sent) != before {
		t.Fatalf("w sent something")
	}
	m = keys(t, nowShell(t, 160, 45), '1')
	m.selectCardKey("task:busmon-charm-b") // In progress: w as before (an ask is open: its page)
	if m = press(t, m, 'w'); m.ui.compose != nil && strings.HasPrefix(m.ui.compose.area.value(), "nudge: ") {
		t.Fatalf("w on an In progress row prefilled a nudge")
	}
}

// Health's a help names the alert line, not For you.
func TestHealthHelpNamesAlertLine(t *testing.T) {
	for _, b := range append(append([]binding{}, panelBindings...), overlayBindings...) {
		if strings.Contains(b.Help, "For-you") || strings.Contains(b.Help, "For you's") {
			t.Errorf("%s help names For you: %q", b.Keys, b.Help)
		}
	}
}

func slicesRow(m nowModel, ok func(nowRow) bool) bool {
	for _, r := range m.Rows {
		if ok(r) {
			return true
		}
	}
	return false
}
