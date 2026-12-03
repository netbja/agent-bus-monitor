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
	case PanelRequests:
		switch {
		case key == "asks", has("ask:"):
			return "answer", true
		case has("req:"):
			return "request", true
		case has("thr:"):
			return "thread", true
		case key == "fold", key == reqNoticesKey, has("grp:"), has("older:"):
			return inPlace("fold", "unfold")
		case has("ntc:"):
			return "notices", true
		}
	case PanelAgents:
		if key != "" {
			return "agent", true
		}
	case PanelBoard:
		if key != "" {
			return "task", true
		}
	case PanelNow: // a row's drawer, a section's fold (busmon-three-tabs §4.4, §4.5)
		if has(nowSecKey) {
			return inPlace("fold", "unfold")
		}
		if !has(nowDrawerKey) {
			return inPlace("fold", "expand")
		}
	case PanelPlan: // a task's page, or a folded section opened in place (below the wide tier)
		switch {
		case has(planTabTask):
			return "task", true
		case has(planTabFold):
			return "unfold", true
		}
	case PanelWork:
		switch {
		case has("ask:"):
			return "answer", true
		case has("wait:"), has("prompt:"), has(workAgentPrefix):
			return "agent", true
		case has("gate:"), has("thr:"):
			return "thread", true
		case has("req:"):
			return "request", true
		case has("plan:"):
			return "task", true
		case has("merge:"):
			return "PR", true
		case has("health:"):
			return "health", true
		case has(workIdeaPrefix), has(workNotePrefix):
			return "where", true
		case key == workFoldBetween:
			return "board", true
		case key == workFoldDone:
			return "done", true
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
	if m.mode() == ModeShell && m.ui.focus == PanelWork && m.lists.work.kanban != nil { // the Kanban's levels (work_focus.go)
		switch {
		case (act == ActTabNext || act == ActNextPanel) && m.ui.workLevel != workAtTabs:
			return "column" // ←→ and tab choose or change column
		case act == ActOpen && m.ui.workLevel == workAtTabs:
			return "columns"
		case act == ActOpen && m.ui.workLevel == workAtCols:
			return "cards"
		}
	}
	if act != ActOpen || m.mode() != ModeShell {
		return ""
	}
	w, _ := rowHint(m.ui.focus, m.selectedItem(m.ui.focus))
	return w
}
