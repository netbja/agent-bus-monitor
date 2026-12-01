package main

import (
	"testing"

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
	s.agents["docs"] = &agentState{state: "waiting", message: "which order?", registered: true}
	notice := noticeEv(1, 0, "docs", "master")
	notice.Needs = bus.NeedsAnswer
	items, _ := itemsOf(s, needsRep(0, "docs", bus.NeedsAnswer, "Which order for the notes?"), notice)
	for _, it := range items {
		if it.Needs != "" {
			t.Fatalf("a report to master lends its needs: %+v", it)
		}
	}
}
