package main

import (
	"sort"
	"time"
)

type attentionItem struct {
	Key      string
	Agent    string
	Text     string
	At       time.Time
	AskID    string
	Question string
	Rank     int    // the For you rank (rankAsk … rankUnread); the shell's list only
	Count    int    // an ask's open questions
	EventID  string   // an unread line's entry
	IDs      []string // every entry an unread row stands for (a report's notices to the person)
	By       string // a gate's challenger (the gated agent is Agent)
	Unread   bool   // an ask whose Activity line is unread: folded into its row
	// Needs is what a --needs report asks of the person on this item
	// (triage-dedupe §3): answer or read, its own item or one it folded into.
	Needs string
	// Task is the board task a report names (report --task): its item joins
	// that task's card (board-plan-refinements §3.4).
	Task string
	// Held are every Activity line folded into the item (triage-unread §4),
	// by their lines' ids: its own (IDs) and the lines it took in (an ask's
	// line, a waiting agent's newest report, a --needs line naming it). Mark
	// all read never marks one of them.
	Held   []string
	Head   string // a merge item's head: its page's key (the item's own key is its PR's)
	Branch string // a merge item's branch: a line naming it attaches to it
	Bar    string // a report's suggested actions as its row shows them (status-summary §5.4); run on its page
	// A merge row's verdict as the pass stored it (merge-ready §3, never
	// re-derived), its PR number and title.
	Number  int
	Title   string
	Ready   bool
	Reasons []string
}

func dueAttention(items []attentionItem, cache *busmonCache, now time.Time, popupAfter time.Duration) []attentionItem {
	if popupAfter <= 0 {
		return nil
	}
	var out []attentionItem
	for _, item := range items {
		if item.At.IsZero() || now.Sub(item.At) < popupAfter || cache.snoozed(item.Key, now) {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		if out[i].Agent != out[j].Agent {
			return out[i].Agent < out[j].Agent
		}
		return out[i].Key < out[j].Key
	})
	return out
}
