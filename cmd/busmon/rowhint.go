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
	case PanelForYou:
		switch {
		case has("ask:"):
			return "answer", true
		case has("wait:"), has("prompt:"):
			return "agent", true
		case has("gate:"):
			return "thread", true
		case has(planNextPrefix):
			return "task", true
		case key == forYouResumeKey:
			return "resume", true
		case key == forYouStartKey:
			return "start", true
		case key == forYouBaseKey:
			return "delivery base", true
		case key == mergeUnknownKey:
			return rowNoPair, true
		case has("merge:"):
			return "PR", true
		case has("health:"):
			return "health", true
		}
	case PanelActivity:
		if key != "" {
			return inPlace("full text", "expand")
		}
	case PanelAgents:
		if key != "" {
			return "agent", true
		}
	case PanelNow: // a card's drawer, a group's fold (busmon-kanban §5)
		if has(nowGroupKey) || key == boardFoldQueued || key == boardFoldOther {
			return inPlace("fold", "unfold")
		}
		// a card: its first item's act, the model's word (enterWord, board-redesign §3.2)
	case PanelPlan: // a task's page, or a folded section opened in place (below the wide tier)
		switch {
		case has(planTabTask):
			return "task", true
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
	if act != ActOpen {
		return m.planKeyHint(act)
	}
	w, _ := m.enterWord(m.ui.focus)
	return w
}

// enterWord is the footer's word for Enter on panel p's selected row: a
// Board card's names what its first item's key does (board-redesign §3.2:
// enter runs it; none, no pair), or at the narrow tier the detail it opens;
// every other row's is rowHint's.
func (m Model) enterWord(p PanelID) (string, bool) {
	it := m.selectedItem(p)
	if p != PanelNow || it.Key == "" {
		return rowHint(p, it)
	}
	if _, ok := m.nowRowByKey(it.Key); !ok {
		return rowHint(p, it)
	}
	if m.layout.Tier == TierNarrow && !m.ui.now.detail {
		return "detail", true
	}
	if _, word, ok := m.boardEnter(it.Key); ok {
		return word, true
	}
	return rowNoPair, true
}

// planKeyHint is the footer's word for a Plan key on the selected row
// (busmon-agy-p2-8, the strip's keys moved to the footer): a n x on an
// UNPLANNED item only, z on a sorted one, d its sorted items there, D the
// draft's name while one waits; "" (the key's own word) otherwise.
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
	case ActPlanDraft:
		k := planDraftKey(m.snap.planState)
		if k == "" {
			return rowNoPair
		}
		return strings.TrimPrefix(k, "D ")
	}
	return ""
}
