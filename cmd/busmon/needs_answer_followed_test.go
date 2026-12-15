package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// busmon-needs-answer-popup: a --needs answer report the person answered by a
// typed directive to its sender (from the reply key, the compose window, the
// chat or another busmon) is answered: its For you item goes and the
// decisions reminder never raises it again. Before, only a send from the
// report's own open page counted, and the reply key closes that page first,
// so the reminder came back after every snooze (5 to 8 times, the person's
// report 1797349045355-0).

// followedShell: master's --needs answer report to charlie and its notice,
// the reminder owed a minute after, nothing snoozed.
func followedShell(t *testing.T, extra ...bus.Event) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{
		"master": {registered: true, state: "idle"}, "coder": {registered: true, state: "idle"},
	}, person: "charlie"}
	set := busmonSettings{PopupAfter: time.Minute, Snooze: 15 * time.Minute}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st, settings: set, cache: &busmonCache{Project: "demo"}})
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	rep := needsRep(10, "master", bus.NeedsAnswer, "retire --now is refused from my terminal")
	n := noticeEv(11, 10, "master", "charlie")
	n.Needs = bus.NeedsAnswer
	evs := append([]bus.Event{rep, n}, extra...)
	slices.SortStableFunc(evs, func(a, b bus.Event) int { return strings.Compare(a.ID, b.ID) }) // rid ids share their width
	m = step(t, m, tailMsg{events: evs})
	return pollFold(t, m, time.Hour)
}

// pollFold is a poll d after the reports' own time (rid's foldBase).
func pollFold(t *testing.T, m Model, d time.Duration) Model {
	t.Helper()
	at := time.UnixMilli(foldBase).Add(d)
	return step(t, m, pollMsg{snap: takeSnapshot(m.cfg.st, at), at: at})
}

func typedBy(ms int64, from, to string) bus.Event {
	return bus.Event{Kind: "cmd", ID: rid(ms), Type: bus.CmdDirective, From: from, Target: to,
		Message: "re: retire --now is refused from my terminal\nI closed it by hand", Human: true, Typed: true}
}

func hasReportItem(m Model) bool {
	return slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Key == "report:"+rid(10) })
}

func TestNeedsAnswerFollowedByATypedDirective(t *testing.T) {
	// Unanswered: listed, and the reminder raises it.
	m := followedShell(t)
	if !hasReportItem(m) || m.ui.reminder == nil {
		t.Fatalf("unanswered: item %v, reminder %v", hasReportItem(m), m.ui.reminder != nil)
	}
	// The person's typed directive to master, after it: answered.
	m = followedShell(t, typedBy(12, "charlie", "master"))
	if hasReportItem(m) || m.ui.reminder != nil {
		t.Fatalf("answered by a typed directive: item %v, reminder %v", hasReportItem(m), m.ui.reminder != nil)
	}
	for _, s := range []time.Duration{2 * time.Hour, 5 * time.Hour} { // past every snooze: never again
		m = pollFold(t, m, s)
		if m.ui.reminder != nil {
			t.Fatalf("raised again at +%v", s)
		}
	}

	// What is not an answer keeps it.
	agentWrote := typedBy(12, "charlie", "master")
	agentWrote.Human, agentWrote.Typed = false, false
	notTyped := typedBy(12, "charlie", "master")
	notTyped.Typed = false // composed by agentbus in the person's name
	askAnswer := typedBy(12, "charlie", "master")
	askAnswer.Type = bus.CmdReply // an ask's answer (bus.Answer: human, typed, type=reply) answers its ask, not this report (reviewer-codex)
	for name, ev := range map[string]bus.Event{
		"an ask's answer":           askAnswer,
		"to another agent":          typedBy(12, "charlie", "coder"),
		"before the report":         typedBy(5, "charlie", "master"),
		"not the person's":          agentWrote,
		"not typed":                 notTyped,
		"by someone not the person": typedBy(12, "dave", "master"),
	} {
		if m := followedShell(t, ev); !hasReportItem(m) {
			t.Errorf("%s: closed the item", name)
		}
	}
}

// reportShell: master's report to charlie sent with needs (none for a plain
// report) and its notice, the reminder owed a minute after, nothing snoozed.
func reportShell(t *testing.T, needs string) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{"master": {registered: true, state: "idle"}}, person: "charlie"}
	set := busmonSettings{PopupAfter: time.Minute, Snooze: 15 * time.Minute}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st, settings: set, cache: &busmonCache{Project: "demo"}})
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	rep := needsRep(10, "master", needs, "#1174 is ready to merge\n\n## What is left for you\n- merge #1174")
	n := noticeEv(11, 10, "master", "charlie")
	n.Needs = needs
	m = step(t, m, tailMsg{events: []bus.Event{rep, n}})
	return pollFold(t, m, time.Hour)
}

// The person's second evidence (1797352101806-0): master's plain report, a
// "What is left for you" section in it, raised an "answer master" reminder.
// Only a --needs answer report is a decision the reminder raises; a report to
// read stays in For you, marked read, and never pops.
func TestOnlyANeedsAnswerReportRaisesTheReminder(t *testing.T) {
	for _, needs := range []string{"", bus.NeedsRead} {
		m := reportShell(t, needs)
		i := slices.IndexFunc(m.forYou, func(it attentionItem) bool { return it.Key == "report:"+rid(10) })
		if i < 0 || m.forYou[i].Needs != bus.NeedsRead {
			t.Fatalf("needs %q: For you %+v, want its item to read", needs, m.forYou)
		}
		for _, s := range []time.Duration{time.Hour, 2 * time.Hour, 5 * time.Hour} {
			if m = pollFold(t, m, s); m.ui.reminder != nil {
				t.Fatalf("needs %q: reminder raised at +%v: %+v", needs, s, m.ui.reminder.items)
			}
		}
	}
	m := reportShell(t, bus.NeedsAnswer)
	if m.ui.reminder == nil || len(m.ui.reminder.items) != 1 || m.ui.reminder.items[0].Key != "report:"+rid(10) {
		t.Fatalf("--needs answer: reminder %+v, want its one item", m.ui.reminder)
	}
}
