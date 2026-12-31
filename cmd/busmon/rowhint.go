package main

import "strings"

// rowNoPair is rowHint's answer for a row whose Enter does nothing: the
// footer draws no enter pair there, so it never offers what Enter does not do
// (busmon-queue-triage §5.1, merge:unknown).
const rowNoPair = "\x00"

// rowHint is the footer's word for Enter on the selected row of panel p
// (busmon-queue-triage §5.1, busmon-row-actions), from the row's key and,
// for a row Enter changes in place, whether it is open (it.Expanded): the
// facts Enter itself reads. It names the page Enter opens, never an act the
// person then does there (an ask's "answer" is its page, the answer form);
// an in-place row's word names the change; rowNoPair where Enter does
// nothing (merge:unknown, or no row selected). known is false for a key outside the table, which keeps the
// binding's own word.
func rowHint(p PanelID, it ListItem) (word string, known bool) {
	key := it.Key
	if key == "" { // no row selected: Enter does nothing, no pair (the person's decision, 2026-11-07)
		return rowNoPair, true
	}
	inPlace := func(open, closed string) (string, bool) {
		if it.Expanded {
			return open, true
		}
		return closed, true
	}
	has := func(prefix string) bool { return strings.HasPrefix(key, prefix) }
	switch p {
	case PanelActivity:
		if key != "" {
			return inPlace("full text", "expand")
		}
	case PanelAgents:
		if key != "" {
			return "agent", true
		}
	case PanelNow: // a card's drawer, a group's fold (busmon-kanban §5)
		if has(nowGroupKey) {
			return inPlace("fold", "unfold")
		}
		if key == queueLineKey { // the Queue's collapsed line (board-v3-plan §4)
			return "open", true
		}
		// a card: the model's word (enterWord)
	case PanelPlan: // a task's page, or a folded section opened in place (below the wide tier)
		switch {
		case has(planTabTask):
			return "task", true
		case has(planTabGroup), // a group's row (redesign build plan §5.2)
			key == planTabUnplanned+planUnplannedFoldKey: // the Unplanned fold (board-v3-plan §5.2)
			return inPlace("fold", "unfold")
		case has(planTabFold):
			return "unfold", true
		}
	}
	return "", false
}

// selectedItem is the selected row of list p (the zero item when none is).
func (m Model) selectedItem(p PanelID) ListItem {
	l := m.lists.of(p)
	sel := l.Selected()
	for _, it := range l.items {
		if it.Key == sel && sel != "" {
			return it
		}
	}
	return ListItem{}
}

// shellHint is the footer's word on the main screen (ModeShell only, never
// the picker's or a text mode's): Enter's on the selected row (rowHint),
// else the binding's own.
func (m Model) shellHint(act Action) string {
	if m.mode() != ModeShell {
		return ""
	}
	if act == ActChat {
		return m.chatWord()
	}
	if m.ui.focus == PanelNow && act != ActOpen { // the selected card's say (board-plan-chat-r3 §1.2)
		if w, ok := m.boardKeyHint(act); ok {
			return w
		}
	}
	if act != ActOpen {
		return m.planKeyHint(act)
	}
	w, _ := m.enterWord(m.ui.focus)
	return w
}

// cardOpens is Enter's word on a Board card: its window (card_window.go).
const cardOpens = "open"

// enterWord is the footer's word for Enter on panel p's selected row: a
// Board card's window, or at the narrow tier the detail it opens first; every
// other row's is rowHint's.
func (m Model) enterWord(p PanelID) (string, bool) {
	it := m.selectedItem(p)
	if p == PanelAgents && m.agentsDrawn() { // the strip: its line, or a row opened in place (agents_view.go)
		switch {
		case m.ui.agentsView == agentsLine:
			return "who", true
		case it.Key == "":
			return rowNoPair, true
		case it.Key == m.ui.agentOpen:
			return "close", true
		}
		return "open", true
	}
	if p != PanelNow || it.Key == "" {
		return rowHint(p, it)
	}
	if _, ok := m.nowRowByKey(it.Key); !ok {
		return rowHint(p, it)
	}
	if m.layout.Tier == TierNarrow && !m.ui.now.detail {
		return "detail", true
	}
	if _, ok := m.boardCardOf(it.Key); ok {
		return cardOpens, true
	}
	return rowNoPair, true
}

// planKeyHint is the footer's word for a Plan key on the selected row
// (busmon-agy-p2-8, the strip's keys moved to the footer): a n x on an
// UNPLANNED item only, z on a sorted one, d its sorted items there, D the
// draft's name while one waits, F and W what they do next; "" (the key's own word) otherwise.
func (m Model) planKeyHint(act Action) string {
	if m.ui.focus != PanelPlan {
		return ""
	}
	it, unplanned := m.planSelectedUnplanned()
	switch act {
	case ActPlanAttach, ActPlanNext, ActPlanIgnore:
		if !unplanned {
			return rowNoPair
		}
	case ActPlanUndo:
		if !unplanned || !planSortDone(it.Sort) {
			return rowNoPair
		}
	case ActShowDone:
		if unplanned {
			return "sorted"
		}
	case ActPlanGroups:
		switch {
		case len(m.planFoldable()) == 0:
			return rowNoPair
		case m.planAllOpen():
			return "fold all"
		}
		return "open all"
	case ActPlanWaits:
		switch {
		case m.planDraftShown() || !m.ui.plan.byWait && len(m.planFoldable()) == 0:
			return rowNoPair
		case m.ui.plan.byWait:
			return "by group"
		}
	case ActPlanDraft:
		k := planDraftKey(m.snap.planState)
		if k == "" {
			return rowNoPair
		}
		return strings.TrimPrefix(k, "D ")
	}
	return ""
}
