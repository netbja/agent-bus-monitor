package main

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// foryou-needs-master: a --needs report asks something of the person only
// when it is addressed to the person (its notice to them, triage-dedupe §3's
// "report master --to <person> --needs"): one --to master, or to another
// agent, or to nobody, is no For you item and lends no "needs" to one.
func TestTriageNeedsOnlyForThePerson(t *testing.T) {
	s := targetSnap() // the person is bob
	s.mergeQ.Items = nil
	s.mergeQRead = false
	to := func(target string) bus.Event {
		e := noticeEv(1, 0, "docs", target)
		e.Needs = bus.NeedsAnswer
		return e
	}
	rep := needsRep(0, "docs", bus.NeedsAnswer, "Which order for the notes?")
	for name, c := range map[string]struct {
		evs  []bus.Event
		item bool
	}{
		"to master":          {[]bus.Event{rep, to("master")}, false},
		"to another agent":   {[]bus.Event{rep, to("coder")}, false},
		"to nobody":          {[]bus.Event{rep}, false},
		"to the person":      {[]bus.Event{rep, to("bob")}, true},
		"to master and bob":  {[]bus.Event{rep, to("master"), func() bus.Event { e := to("bob"); e.ID = rid(2); return e }()}, true},
		"a notice to master": {[]bus.Event{to("master")}, false}, // its report not at hand
	} {
		items, _ := itemsOf(s, c.evs...)
		var got []attentionItem
		for _, it := range items {
			if it.Needs != "" || it.Rank == rankReport {
				got = append(got, it)
			}
		}
		if (len(got) == 1 && got[0].Needs == bus.NeedsAnswer) != c.item || len(got) > 1 {
			t.Errorf("%s: %+v", name, items)
		}
	}
}

// A waiting agent's newest --needs report to master does not mark its wait
// as needing the person's answer.
func TestTriageNeedsToMasterNotOnAWait(t *testing.T) {
	s := targetSnap()
	s.mergeQ.Items = nil
	s.mergeQRead = false
	s.agents["docs"] = atPrompt(&agentState{state: "waiting", message: "which order?", registered: true}, shellNow, shellNow)
	notice := noticeEv(1, 0, "docs", "master")
	notice.Needs = bus.NeedsAnswer
	items, _ := itemsOf(s, needsRep(0, "docs", bus.NeedsAnswer, "Which order for the notes?"), notice)
	for _, it := range items {
		if it.Needs != "" {
			t.Fatalf("a report to master lends its needs: %+v", it)
		}
	}
}

// needsRepTo is a --needs report whose addressees (field to) are to.
func needsRepTo(ms int64, agent, needs, msg, to string) bus.Event {
	e := needsRep(ms, agent, needs, msg)
	e.To = to
	return e
}

// A report naming the person among its addressees asks them, its notice
// here or not yet; naming master only, it does not.
func TestTriageNeedsByTheReportsAddressees(t *testing.T) {
	s := targetSnap()
	s.mergeQ.Items = nil
	s.mergeQRead = false
	for to, want := range map[string]bool{"bob": true, "master,bob": true, "master": false, "": false, "bobby": false} {
		items, _ := itemsOf(s, needsRepTo(0, "docs", bus.NeedsAnswer, "Which order?", to))
		got := len(items) == 1 && items[0].Rank == rankReport && items[0].Needs == bus.NeedsAnswer
		if got != want {
			t.Errorf("to %q: %+v", to, items)
		}
	}
	// busmon's default identity is no person: nothing is addressed to it.
	if reportToPerson(needsRepTo(0, "docs", bus.NeedsAnswer, "q", defaultHuman), defaultHuman) {
		t.Error("the default identity is a person")
	}
}

// reviewer-codex on r1: a --needs read report addressed to the person whose
// notice is not here yet is the person's unread entry itself: listed until
// it is read; one to master is not, read or not.
func TestTriageNeedsReadReportOnly(t *testing.T) {
	s := targetSnap()
	s.mergeQ.Items = nil
	s.mergeQRead = false
	items, f := itemsOf(s, needsRepTo(0, "docs", bus.NeedsRead, "Release notes to read", "bob"))
	if len(items) != 1 || items[0].Rank != rankReport || items[0].Needs != bus.NeedsRead || !items[0].Unread {
		t.Fatalf("to bob, unread: %+v", items)
	}
	if n := activityUnread(f.feed); n != 1 {
		t.Fatalf("Activity's unread marks: %d, want the report", n)
	}
	if items, f = itemsOf(s, needsRepTo(0, "docs", bus.NeedsRead, "Release notes to read", "master")); len(items) != 0 || activityUnread(f.feed) != 0 {
		t.Fatalf("to master: %+v", items)
	}
}

// reviewer-codex on r2: the report addressed to the person, its notice not
// here, is read by opening it, as the person does: T, down to its card, v.
// Its read is recorded (unread.forPerson holds it), its mark goes, and For
// you no longer lists it.
func TestTriageReadReportOpenedIsRead(t *testing.T) {
	at := shellNow.Add(-40 * time.Second).UnixMilli()
	rep := bus.Event{Kind: "report", ID: fmt.Sprintf("%d-0", at), Agent: "docs", RKind: "note",
		Message: "Release notes to read", Needs: bus.NeedsRead, To: "charlie"}
	m := mrShell(t, rep)
	if !unreadLine(m, rep.ID) || !slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rankReport }) {
		t.Fatalf("not unread, or not in For you: %+v", m.forYou)
	}
	// The report names no task: its card is master's chat's (board-redesign §4.1); Ctrl+R unfolds it
	// in the chat, V opens its page (chat-v3-plan C3).
	card, ok := inboxCardOf(&m, "report", "")
	if !ok {
		t.Fatalf("no report card in master's chat: %+v", m.inboxOpen())
	}
	m = keys(t, inboxFocusOn(t, openChat(t, m, "master"), card.key), kCtrlR, 'V')
	if top := m.rd.top(); top == nil || top.kind != ovMessage || top.ev.ID != rep.ID {
		t.Fatalf("enter did not open the report: %+v", top)
	}
	m = keys(t, m, kEsc, kEsc)
	m.refresh()
	if !m.feed.unread.read[rep.ID] || unreadLine(m, rep.ID) {
		t.Fatalf("opened, not read: read %v, mark unread %v", m.feed.unread.read[rep.ID], unreadLine(m, rep.ID))
	}
	if slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rankReport }) {
		t.Fatalf("read, still listed: %+v", m.forYou)
	}
}
