package main

import (
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Board round 2 item 1, the person's answer to "Rapports" (option 1): a
// report master addresses to the person is in For you until read, even
// without --needs; another agent's stays in Activity only.
func TestForYouMasterReportsUntilRead(t *testing.T) {
	s := targetSnap() // the person is bob
	s.mergeQ.Items, s.mergeQRead = nil, false
	s.pilot = "master"
	rep := func(agent, to string) bus.Event {
		e := repEv(0, agent, "the release is tagged")
		e.To = to
		return e
	}
	for name, c := range map[string]struct {
		ev   bus.Event
		item bool
	}{
		"master to the person":          {rep("master", "bob"), true},
		"master to the person and docs": {rep("master", "docs,bob"), true},
		"master to nobody":              {rep("master", ""), false},
		"master to docs":                {rep("master", "docs"), false},
		"another agent to the person":   {rep("docs", "bob"), false},
	} {
		items, f := itemsOf(s, c.ev)
		got := len(items) == 1 && items[0].Rank == rankReport && items[0].Needs == bus.NeedsRead
		if got != c.item || (!c.item && len(items) != 0) {
			t.Errorf("%s: %+v", name, items)
		}
		if !c.item {
			continue
		}
		// read: it goes
		f.unread.read[c.ev.ID] = true
		marks := f.unread.marks(f.feed, nil)
		for i := range f.feed {
			f.feed[i].mark = marks[f.feed[i].ev.ID]
		}
		if left := forYou(s, f.feed); len(left) != 0 {
			t.Errorf("%s: still in For you once read: %+v", name, left)
		}
	}
}

// The pilot is master's role whatever its name: a report from another
// pilot is master's.
func TestForYouPilotReportsUntilRead(t *testing.T) {
	s := targetSnap()
	s.mergeQ.Items, s.mergeQRead = nil, false
	s.pilot = "lead"
	e := repEv(0, "lead", "done")
	e.To = "bob"
	if items, _ := itemsOf(s, e); len(items) != 1 || items[0].Needs != bus.NeedsRead {
		t.Fatalf("the pilot's report: %+v", items)
	}
}
